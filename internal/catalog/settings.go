package catalog

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

type SettingEntry struct {
	PlacementID, ExclusionID                   int64 `json:",omitempty"`
	Tool, Config, Setting, Key, Value, Created string
	Active                                     bool
}

type Exclusion struct {
	ID, ItemID, WorkspaceID int64
	State                   string
	Tools                   []string
	UpdatedAt               int64
}

type ExclusionExclude struct {
	GitCommon, Pattern string
	ExclusionID        int64
}

type ExclusionChange struct {
	Exclusion Exclusion
	Settings  []SettingEntry
	Excludes  []Exclude
}

type SettingOwnerRef struct{ PlacementID, ExclusionID int64 }

const settingColumns = `placement_id, exclusion_id, tool, config, setting, key, value, created, active`

func scanSettings(rows *sql.Rows) ([]SettingEntry, error) {
	defer rows.Close()
	var out []SettingEntry
	for rows.Next() {
		var e SettingEntry
		var placement, exclusion sql.NullInt64
		if err := rows.Scan(&placement, &exclusion, &e.Tool, &e.Config, &e.Setting, &e.Key, &e.Value, &e.Created, &e.Active); err != nil {
			return nil, err
		}
		e.PlacementID, e.ExclusionID = placement.Int64, exclusion.Int64
		out = append(out, e)
	}
	return out, rows.Err()
}

func insertSetting(tx *sql.Tx, e SettingEntry) error {
	_, err := tx.Exec(`INSERT INTO catalog_setting_entries(`+settingColumns+`) VALUES(?,?,?,?,?,?,?,?,?)`,
		nullID(e.PlacementID), nullID(e.ExclusionID), e.Tool, e.Config, e.Setting, e.Key, e.Value, e.Created, e.Active)
	return err
}

func (c *Catalog) SettingEntries(placementID int64) ([]SettingEntry, error) {
	rows, err := c.db.Query(`SELECT `+settingColumns+` FROM catalog_setting_entries WHERE placement_id=? ORDER BY id`, placementID)
	if err != nil {
		return nil, err
	}
	return scanSettings(rows)
}

func (c *Catalog) ExclusionSettings(exclusionID int64) ([]SettingEntry, error) {
	rows, err := c.db.Query(`SELECT `+settingColumns+` FROM catalog_setting_entries WHERE exclusion_id=? ORDER BY id`, exclusionID)
	if err != nil {
		return nil, err
	}
	return scanSettings(rows)
}

func (c *Catalog) SettingOwner(config, setting, key string) (SettingOwnerRef, error) {
	var placement, exclusion sql.NullInt64
	err := c.db.QueryRow(`SELECT placement_id, exclusion_id FROM catalog_setting_entries WHERE config=? AND setting=? AND key=? AND active=1`, config, setting, key).Scan(&placement, &exclusion)
	if errors.Is(err, sql.ErrNoRows) {
		return SettingOwnerRef{}, ErrNotFound
	}
	return SettingOwnerRef{PlacementID: placement.Int64, ExclusionID: exclusion.Int64}, err
}

const exclusionColumns = `id, item_id, workspace_id, state, tools, updated_at`

func scanExclusion(row interface{ Scan(...any) error }) (Exclusion, error) {
	var x Exclusion
	var tools string
	if err := row.Scan(&x.ID, &x.ItemID, &x.WorkspaceID, &x.State, &tools, &x.UpdatedAt); err != nil {
		return x, err
	}
	var err error
	x.Tools, err = decodeTools(tools)
	return x, err
}

func (c *Catalog) Exclusion(itemID, workspaceID int64) (Exclusion, error) {
	x, err := scanExclusion(c.db.QueryRow(`SELECT `+exclusionColumns+` FROM catalog_exclusions WHERE item_id=? AND workspace_id=?`, itemID, workspaceID))
	if errors.Is(err, sql.ErrNoRows) {
		return x, ErrNotFound
	}
	return x, err
}

func (c *Catalog) ExclusionByID(id int64) (Exclusion, error) {
	x, err := scanExclusion(c.db.QueryRow(`SELECT `+exclusionColumns+` FROM catalog_exclusions WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return x, ErrNotFound
	}
	return x, err
}

func (c *Catalog) Exclusions(f PlacementFilter) ([]Exclusion, error) {
	rows, err := c.db.Query(`SELECT `+exclusionColumns+` FROM catalog_exclusions
		WHERE (?1=0 OR item_id=?1) AND (?2=0 OR workspace_id=?2) AND (?3='' OR state=?3) ORDER BY id`, f.ItemID, f.WorkspaceID, f.State)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Exclusion
	for rows.Next() {
		x, err := scanExclusion(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (c *Catalog) ExclusionExcludes(exclusionID int64) ([]Exclude, error) {
	rows, err := c.db.Query(`SELECT git_common, pattern FROM catalog_exclusion_excludes WHERE exclusion_id=? ORDER BY git_common, pattern`, exclusionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Exclude
	for rows.Next() {
		var e Exclude
		if err := rows.Scan(&e.GitCommon, &e.Pattern); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// SaveExclusion replaces the exclusion's setting rows only when Settings is non-nil.
func (c *Catalog) SaveExclusion(ch ExclusionChange) (int64, error) {
	x := ch.Exclusion
	if err := checkState(x.State); err != nil {
		return 0, fmt.Errorf("exclusion: %w", err)
	}
	tools, err := encodeTools(x.Tools)
	if err != nil {
		return 0, err
	}
	tx, err := c.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	now := time.Now().Unix()
	if _, err := tx.Exec(`INSERT INTO catalog_exclusions(item_id, workspace_id, state, tools, updated_at) VALUES(?,?,?,?,?)
		ON CONFLICT(item_id, workspace_id) DO UPDATE SET state=excluded.state, tools=excluded.tools, updated_at=excluded.updated_at`,
		x.ItemID, x.WorkspaceID, x.State, tools, now); err != nil {
		return 0, err
	}
	var id int64
	if err := tx.QueryRow(`SELECT id FROM catalog_exclusions WHERE item_id=? AND workspace_id=?`, x.ItemID, x.WorkspaceID).Scan(&id); err != nil {
		return 0, err
	}
	if ch.Settings != nil {
		if _, err := tx.Exec(`DELETE FROM catalog_setting_entries WHERE exclusion_id=?`, id); err != nil {
			return 0, err
		}
		for _, e := range ch.Settings {
			e.PlacementID, e.ExclusionID = 0, id
			if err := insertSetting(tx, e); err != nil {
				return 0, err
			}
		}
	}
	if _, err := tx.Exec(`DELETE FROM catalog_exclusion_excludes WHERE exclusion_id=?`, id); err != nil {
		return 0, err
	}
	for _, ex := range ch.Excludes {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO catalog_exclusion_excludes(git_common, pattern, exclusion_id) VALUES(?,?,?)`, ex.GitCommon, ex.Pattern, id); err != nil {
			return 0, err
		}
	}
	return id, tx.Commit()
}

func snapshotSettings(q querier, column string, id int64) ([]SettingEntry, error) {
	rows, err := q.Query(`SELECT `+settingColumns+` FROM catalog_setting_entries WHERE `+column+`=? ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	return scanSettings(rows)
}

func snapshotExclusions(tx *sql.Tx, s *Snapshot) error {
	for _, k := range s.Keys {
		x, err := scanExclusion(tx.QueryRow(`SELECT `+exclusionColumns+` FROM catalog_exclusions WHERE item_id=? AND workspace_id=?`, k.ItemID, k.WorkspaceID))
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		s.Exclusions = append(s.Exclusions, x)
		settings, err := snapshotSettings(tx, "exclusion_id", x.ID)
		if err != nil {
			return err
		}
		s.Settings = append(s.Settings, settings...)
		rows, err := tx.Query(`SELECT git_common, pattern, exclusion_id FROM catalog_exclusion_excludes WHERE exclusion_id=? ORDER BY git_common, pattern`, x.ID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var e ExclusionExclude
			if err := rows.Scan(&e.GitCommon, &e.Pattern, &e.ExclusionID); err != nil {
				rows.Close()
				return err
			}
			s.ExclusionExcludes = append(s.ExclusionExcludes, e)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func deleteExclusion(tx *sql.Tx, k PlacementKey) error {
	var id int64
	err := tx.QueryRow(`SELECT id FROM catalog_exclusions WHERE item_id=? AND workspace_id=?`, k.ItemID, k.WorkspaceID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, stmt := range []string{`DELETE FROM catalog_setting_entries WHERE exclusion_id=?`, `DELETE FROM catalog_exclusion_excludes WHERE exclusion_id=?`, `DELETE FROM catalog_exclusions WHERE id=?`} {
		if _, err := tx.Exec(stmt, id); err != nil {
			return err
		}
	}
	return nil
}

func restoreExclusions(tx *sql.Tx, s Snapshot) error {
	for _, x := range s.Exclusions {
		tools, err := encodeTools(x.Tools)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO catalog_exclusions(id, item_id, workspace_id, state, tools, updated_at) VALUES(?,?,?,?,?,?)`,
			x.ID, x.ItemID, x.WorkspaceID, x.State, tools, x.UpdatedAt); err != nil {
			return err
		}
	}
	for _, e := range s.Settings {
		if err := insertSetting(tx, e); err != nil {
			return err
		}
	}
	for _, e := range s.ExclusionExcludes {
		if _, err := tx.Exec(`INSERT INTO catalog_exclusion_excludes(git_common, pattern, exclusion_id) VALUES(?,?,?)`, e.GitCommon, e.Pattern, e.ExclusionID); err != nil {
			return err
		}
	}
	return nil
}

func (c *Catalog) ItemIDByKey(key string) (int64, error) {
	var id int64
	err := c.db.QueryRow(`SELECT id FROM catalog_items WHERE key=?`, key).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return id, err
}
