package catalog

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"
)

type Placement struct {
	ID, ItemID, WorkspaceID, VersionID int64
	State                              string
	Pinned                             bool `json:",omitempty"`
	Tools                              []string
	UpdatedAt                          int64
}

type Projection struct {
	Path        string
	PlacementID int64
	Root        string
	Location    string
	Type        string
	SHA         string
	Mode        uint32
	Link        string
}

type Exclude struct{ GitCommon, Pattern string }

type ExcludeRow struct {
	GitCommon, Pattern string
	PlacementID        int64
}

type Takeover struct {
	WorkspaceID int64
	Kind        string
	At          int64
}

type PlacementKey struct{ ItemID, WorkspaceID int64 }

type FoundSkill struct {
	ItemID     int64
	Name, Path string
}

func (c *Catalog) UnmanagedSkills(workspaceID int64) ([]FoundSkill, error) {
	rows, err := c.db.Query(`SELECT DISTINCT f.item_id, f.name, f.path FROM catalog_findings f
		JOIN catalog_sources s ON s.id=f.source_id AND s.kind='scan'
		WHERE f.workspace_id=? AND f.kind='skill' AND f.item_id IS NOT NULL AND f.version_id IS NOT NULL
		ORDER BY f.path`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FoundSkill{}
	for rows.Next() {
		var skill FoundSkill
		if err := rows.Scan(&skill.ItemID, &skill.Name, &skill.Path); err != nil {
			return nil, err
		}
		out = append(out, skill)
	}
	return out, rows.Err()
}

type PlacementFilter struct {
	ItemID, WorkspaceID int64
	State               string
}

type PlacementChange struct {
	Placement   Placement
	Projections []Projection
	Excludes    []Exclude
	Entries     []ConfigEntry
	Settings    []SettingEntry
	MemoryLines []MemoryLine
	Blocks      []RuleBlock
}

type Snapshot struct {
	Keys              []PlacementKey
	Workspaces        []int64
	Placements        []Placement
	Projections       []Projection
	Excludes          []ExcludeRow
	Takeovers         []Takeover
	Entries           []ConfigEntry      `json:",omitempty"`
	Blocks            []RuleBlock        `json:",omitempty"`
	MemoryLines       []MemoryLine       `json:",omitempty"`
	SourceIDs         []int64            `json:",omitempty"`
	Exclusions        []Exclusion        `json:",omitempty"`
	Settings          []SettingEntry     `json:",omitempty"`
	ExclusionExcludes []ExclusionExclude `json:",omitempty"`
	Sources           []SourcePath       `json:",omitempty"`
}

type SourcePath struct {
	ItemID int64
	Path   string
}

func (c *Catalog) SnapshotSources(s *Snapshot, itemIDs []int64) error {
	s.SourceIDs = nil
	s.Sources = nil
	for _, id := range itemIDs {
		if slices.Contains(s.SourceIDs, id) {
			continue
		}
		s.SourceIDs = append(s.SourceIDs, id)
	}
	slices.Sort(s.SourceIDs)
	for _, id := range s.SourceIDs {
		path, err := c.ItemSource(id)
		if err != nil {
			return err
		}
		if path != "" {
			s.Sources = append(s.Sources, SourcePath{ItemID: id, Path: path})
		}
	}
	return nil
}

type ItemInfo struct {
	ID              int64
	Key, Kind, Name string
	Tools           []string
}

type WorkspaceInfo struct {
	ID                int64
	Key, Name, Remote string
	Global            bool
	Paths             []string
}

type querier interface {
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
}

const placementColumns = `id, item_id, workspace_id, version_id, state, tools, updated_at, follow`

func encodeTools(tools []string) (string, error) {
	sorted := slices.Sorted(slices.Values(tools))
	if sorted == nil {
		sorted = []string{}
	}
	encoded, err := json.Marshal(sorted)
	return string(encoded), err
}

func decodeTools(encoded string) ([]string, error) {
	var tools []string
	if err := json.Unmarshal([]byte(encoded), &tools); err != nil {
		return nil, err
	}
	if tools == nil {
		tools = []string{}
	}
	return tools, nil
}

func scanPlacement(row interface{ Scan(...any) error }) (Placement, error) {
	var p Placement
	var tools string
	var follow int
	if err := row.Scan(&p.ID, &p.ItemID, &p.WorkspaceID, &p.VersionID, &p.State, &tools, &p.UpdatedAt, &follow); err != nil {
		return p, err
	}
	p.Pinned = follow == 0
	var err error
	p.Tools, err = decodeTools(tools)
	return p, err
}

func checkState(state string) error {
	if state != "active" && state != "inactive" {
		return fmt.Errorf("placement state %q", state)
	}
	return nil
}

func (c *Catalog) SavePlacement(ch PlacementChange) (int64, error) {
	p := ch.Placement
	if err := checkState(p.State); err != nil {
		return 0, err
	}
	tools, err := encodeTools(p.Tools)
	if err != nil {
		return 0, err
	}
	now := time.Now().Unix()
	tx, err := c.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	id := p.ID
	if id != 0 {
		_, err = tx.Exec(`INSERT INTO catalog_placements(id, item_id, workspace_id, state, version_id, tools, updated_at, follow) VALUES(?,?,?,?,?,?,?,?)
			ON CONFLICT(id) DO UPDATE SET item_id=excluded.item_id, workspace_id=excluded.workspace_id, state=excluded.state,
			version_id=excluded.version_id, tools=excluded.tools, updated_at=excluded.updated_at, follow=excluded.follow`,
			id, p.ItemID, p.WorkspaceID, p.State, p.VersionID, tools, now, !p.Pinned)
	} else {
		_, err = tx.Exec(`INSERT INTO catalog_placements(item_id, workspace_id, state, version_id, tools, updated_at, follow) VALUES(?,?,?,?,?,?,?)
			ON CONFLICT(item_id, workspace_id) DO UPDATE SET state=excluded.state, version_id=excluded.version_id,
			tools=excluded.tools, updated_at=excluded.updated_at, follow=excluded.follow`,
			p.ItemID, p.WorkspaceID, p.State, p.VersionID, tools, now, !p.Pinned)
		if err == nil {
			err = tx.QueryRow(`SELECT id FROM catalog_placements WHERE item_id=? AND workspace_id=?`, p.ItemID, p.WorkspaceID).Scan(&id)
		}
	}
	if err != nil {
		return 0, err
	}
	if ch.Entries != nil {
		if _, err := tx.Exec(`DELETE FROM catalog_config_entries WHERE placement_id=?`, id); err != nil {
			return 0, err
		}
		for _, entry := range ch.Entries {
			entry.PlacementID = id
			if err := insertConfigEntry(tx, entry); err != nil {
				return 0, err
			}
		}
	}
	if ch.Blocks != nil {
		if _, err := tx.Exec(`DELETE FROM catalog_rule_blocks WHERE placement_id=?`, id); err != nil {
			return 0, err
		}
		for _, b := range ch.Blocks {
			b.PlacementID = id
			if err := insertRuleBlock(tx, b); err != nil {
				return 0, err
			}
		}
	}
	if ch.Settings != nil {
		if _, err := tx.Exec(`DELETE FROM catalog_setting_entries WHERE placement_id=?`, id); err != nil {
			return 0, err
		}
		for _, e := range ch.Settings {
			e.PlacementID, e.ExclusionID = id, 0
			if err := insertSetting(tx, e); err != nil {
				return 0, err
			}
		}
	}
	if ch.MemoryLines != nil {
		if _, err := tx.Exec(`DELETE FROM catalog_memory_lines WHERE placement_id=?`, id); err != nil {
			return 0, err
		}
		for _, line := range ch.MemoryLines {
			line.PlacementID = id
			if err := insertMemoryLine(tx, line); err != nil {
				return 0, err
			}
		}
	}
	if _, err := tx.Exec(`DELETE FROM catalog_projections WHERE placement_id=?`, id); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(`DELETE FROM catalog_excludes WHERE placement_id=?`, id); err != nil {
		return 0, err
	}
	for _, pr := range ch.Projections {
		if _, err := tx.Exec(`INSERT INTO catalog_projections(path, placement_id, root, location, type, sha, mode, link, written_at) VALUES(?,?,?,?,?,?,?,?,?)`,
			pr.Path, id, pr.Root, pr.Location, pr.Type, pr.SHA, pr.Mode, pr.Link, now); err != nil {
			return 0, err
		}
	}
	for _, ex := range ch.Excludes {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO catalog_excludes(git_common, pattern, placement_id) VALUES(?,?,?)`, ex.GitCommon, ex.Pattern, id); err != nil {
			return 0, err
		}
	}
	return id, tx.Commit()
}

func (c *Catalog) Placement(itemID, workspaceID int64) (Placement, error) {
	p, err := scanPlacement(c.db.QueryRow(`SELECT `+placementColumns+` FROM catalog_placements WHERE item_id=? AND workspace_id=?`, itemID, workspaceID))
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
}

func (c *Catalog) PlacementByID(id int64) (Placement, error) {
	p, err := scanPlacement(c.db.QueryRow(`SELECT `+placementColumns+` FROM catalog_placements WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
}

func (c *Catalog) Placements(f PlacementFilter) ([]Placement, error) {
	rows, err := c.db.Query(`SELECT `+placementColumns+` FROM catalog_placements
		WHERE (?1=0 OR item_id=?1) AND (?2=0 OR workspace_id=?2) AND (?3='' OR state=?3) ORDER BY id`, f.ItemID, f.WorkspaceID, f.State)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Placement
	for rows.Next() {
		p, err := scanPlacement(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

const projectionColumns = `path, placement_id, root, location, type, sha, mode, link`

func scanProjections(rows *sql.Rows) ([]Projection, error) {
	defer rows.Close()
	var out []Projection
	for rows.Next() {
		var p Projection
		if err := rows.Scan(&p.Path, &p.PlacementID, &p.Root, &p.Location, &p.Type, &p.SHA, &p.Mode, &p.Link); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (c *Catalog) Projections(placementID int64) ([]Projection, error) {
	rows, err := c.db.Query(`SELECT `+projectionColumns+` FROM catalog_projections WHERE placement_id=? ORDER BY path`, placementID)
	if err != nil {
		return nil, err
	}
	return scanProjections(rows)
}

func (c *Catalog) ProjectionAt(path string) (Projection, error) {
	var p Projection
	err := c.db.QueryRow(`SELECT `+projectionColumns+` FROM catalog_projections WHERE path=?`, path).
		Scan(&p.Path, &p.PlacementID, &p.Root, &p.Location, &p.Type, &p.SHA, &p.Mode, &p.Link)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
}

func (c *Catalog) ExcludePatterns(gitCommon string) ([]string, error) {
	rows, err := c.db.Query(`SELECT pattern FROM catalog_excludes WHERE git_common=?1
		UNION SELECT pattern FROM catalog_exclusion_excludes WHERE git_common=?1 ORDER BY pattern`, gitCommon)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var pattern string
		if err := rows.Scan(&pattern); err != nil {
			return nil, err
		}
		out = append(out, pattern)
	}
	return out, rows.Err()
}

func (c *Catalog) ExcludePatternsExcept(gitCommon string, placementID int64) ([]string, error) {
	rows, err := c.db.Query(`SELECT pattern FROM catalog_excludes WHERE git_common=?1 AND placement_id<>?2
		UNION SELECT pattern FROM catalog_exclusion_excludes WHERE git_common=?1 ORDER BY pattern`, gitCommon, placementID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var pattern string
		if err := rows.Scan(&pattern); err != nil {
			return nil, err
		}
		out = append(out, pattern)
	}
	return out, rows.Err()
}

func (c *Catalog) Excludes(placementID int64) ([]Exclude, error) {
	rows, err := c.db.Query(`SELECT git_common, pattern FROM catalog_excludes WHERE placement_id=? ORDER BY git_common, pattern`, placementID)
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

func (c *Catalog) SetTakeover(t Takeover) error {
	_, err := c.db.Exec(`INSERT INTO catalog_takeovers(workspace_id, kind, at) VALUES(?,?,?)
		ON CONFLICT(workspace_id, kind) DO UPDATE SET at=excluded.at`, t.WorkspaceID, t.Kind, t.At)
	return err
}

func takeovers(q querier, workspaceID int64) ([]Takeover, error) {
	rows, err := q.Query(`SELECT workspace_id, kind, at FROM catalog_takeovers WHERE workspace_id=? ORDER BY kind`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Takeover
	for rows.Next() {
		var t Takeover
		if err := rows.Scan(&t.WorkspaceID, &t.Kind, &t.At); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (c *Catalog) Takeovers(workspaceID int64) ([]Takeover, error) {
	return takeovers(c.db, workspaceID)
}

func (c *Catalog) SnapshotPlacements(keys []PlacementKey, workspaces []int64) (Snapshot, error) {
	tx, err := c.db.Begin()
	if err != nil {
		return Snapshot{}, err
	}
	defer tx.Rollback()
	s := Snapshot{Keys: keys, Workspaces: workspaces}
	for _, k := range keys {
		p, err := scanPlacement(tx.QueryRow(`SELECT `+placementColumns+` FROM catalog_placements WHERE item_id=? AND workspace_id=?`, k.ItemID, k.WorkspaceID))
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return Snapshot{}, err
		}
		s.Placements = append(s.Placements, p)
	}
	slices.SortFunc(s.Placements, func(a, b Placement) int { return int(a.ID - b.ID) })
	for _, p := range s.Placements {
		entryRows, err := tx.Query(`SELECT `+configEntryColumns+` FROM catalog_config_entries WHERE placement_id=? ORDER BY id`, p.ID)
		if err != nil {
			return Snapshot{}, err
		}
		entries, err := scanConfigEntries(entryRows)
		if err != nil {
			return Snapshot{}, err
		}
		s.Entries = append(s.Entries, entries...)
		blockRows, err := tx.Query(`SELECT `+ruleBlockColumns+` FROM catalog_rule_blocks WHERE placement_id=? ORDER BY id`, p.ID)
		if err != nil {
			return Snapshot{}, err
		}
		blocks, err := scanRuleBlocks(blockRows)
		if err != nil {
			return Snapshot{}, err
		}
		s.Blocks = append(s.Blocks, blocks...)
		settings, err := snapshotSettings(tx, "placement_id", p.ID)
		if err != nil {
			return Snapshot{}, err
		}
		s.Settings = append(s.Settings, settings...)
		lineRows, err := tx.Query(`SELECT `+memoryLineColumns+` FROM catalog_memory_lines WHERE placement_id=? ORDER BY id`, p.ID)
		if err != nil {
			return Snapshot{}, err
		}
		lines, err := scanMemoryLines(lineRows)
		if err != nil {
			return Snapshot{}, err
		}
		s.MemoryLines = append(s.MemoryLines, lines...)
		rows, err := tx.Query(`SELECT `+projectionColumns+` FROM catalog_projections WHERE placement_id=?`, p.ID)
		if err != nil {
			return Snapshot{}, err
		}
		projections, err := scanProjections(rows)
		if err != nil {
			return Snapshot{}, err
		}
		s.Projections = append(s.Projections, projections...)
		exrows, err := tx.Query(`SELECT git_common, pattern, placement_id FROM catalog_excludes WHERE placement_id=?`, p.ID)
		if err != nil {
			return Snapshot{}, err
		}
		for exrows.Next() {
			var e ExcludeRow
			if err := exrows.Scan(&e.GitCommon, &e.Pattern, &e.PlacementID); err != nil {
				exrows.Close()
				return Snapshot{}, err
			}
			s.Excludes = append(s.Excludes, e)
		}
		err = exrows.Err()
		exrows.Close()
		if err != nil {
			return Snapshot{}, err
		}
	}
	slices.SortFunc(s.Projections, func(a, b Projection) int {
		if a.Path < b.Path {
			return -1
		} else if a.Path > b.Path {
			return 1
		}
		return 0
	})
	slices.SortFunc(s.Excludes, func(a, b ExcludeRow) int {
		switch {
		case a.GitCommon != b.GitCommon:
			if a.GitCommon < b.GitCommon {
				return -1
			}
			return 1
		case a.Pattern != b.Pattern:
			if a.Pattern < b.Pattern {
				return -1
			}
			return 1
		}
		return int(a.PlacementID - b.PlacementID)
	})
	if err := snapshotExclusions(tx, &s); err != nil {
		return Snapshot{}, err
	}
	for _, w := range workspaces {
		t, err := takeovers(tx, w)
		if err != nil {
			return Snapshot{}, err
		}
		s.Takeovers = append(s.Takeovers, t...)
	}
	slices.SortFunc(s.Takeovers, func(a, b Takeover) int {
		if a.WorkspaceID != b.WorkspaceID {
			return int(a.WorkspaceID - b.WorkspaceID)
		}
		if a.Kind < b.Kind {
			return -1
		} else if a.Kind > b.Kind {
			return 1
		}
		return 0
	})
	return s, nil
}

func (c *Catalog) RestoreSnapshot(s Snapshot) error {
	tx, err := c.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, k := range s.Keys {
		if err := deleteExclusion(tx, k); err != nil {
			return err
		}
		var id int64
		err := tx.QueryRow(`SELECT id FROM catalog_placements WHERE item_id=? AND workspace_id=?`, k.ItemID, k.WorkspaceID).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		for _, stmt := range []string{`DELETE FROM catalog_setting_entries WHERE placement_id=?`, `DELETE FROM catalog_config_entries WHERE placement_id=?`, `DELETE FROM catalog_rule_blocks WHERE placement_id=?`, `DELETE FROM catalog_memory_lines WHERE placement_id=?`, `DELETE FROM catalog_excludes WHERE placement_id=?`, `DELETE FROM catalog_projections WHERE placement_id=?`, `DELETE FROM catalog_placements WHERE id=?`} {
			if _, err := tx.Exec(stmt, id); err != nil {
				return err
			}
		}
	}
	for _, w := range s.Workspaces {
		if _, err := tx.Exec(`DELETE FROM catalog_takeovers WHERE workspace_id=?`, w); err != nil {
			return err
		}
	}
	for _, p := range s.Placements {
		tools, err := encodeTools(p.Tools)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO catalog_placements(id, item_id, workspace_id, state, version_id, tools, updated_at, follow) VALUES(?,?,?,?,?,?,?,?)`,
			p.ID, p.ItemID, p.WorkspaceID, p.State, p.VersionID, tools, p.UpdatedAt, !p.Pinned); err != nil {
			return err
		}
	}
	for _, entry := range s.Entries {
		if err := insertConfigEntry(tx, entry); err != nil {
			return err
		}
	}
	for _, b := range s.Blocks {
		if err := insertRuleBlock(tx, b); err != nil {
			return err
		}
	}
	for _, line := range s.MemoryLines {
		if err := insertMemoryLine(tx, line); err != nil {
			return err
		}
	}
	if err := restoreExclusions(tx, s); err != nil {
		return err
	}
	for _, pr := range s.Projections {
		if _, err := tx.Exec(`INSERT INTO catalog_projections(path, placement_id, root, location, type, sha, mode, link, written_at) VALUES(?,?,?,?,?,?,?,?,?)`,
			pr.Path, pr.PlacementID, pr.Root, pr.Location, pr.Type, pr.SHA, pr.Mode, pr.Link, time.Now().Unix()); err != nil {
			return err
		}
	}
	for _, e := range s.Excludes {
		if _, err := tx.Exec(`INSERT INTO catalog_excludes(git_common, pattern, placement_id) VALUES(?,?,?)`, e.GitCommon, e.Pattern, e.PlacementID); err != nil {
			return err
		}
	}
	for _, t := range s.Takeovers {
		if _, err := tx.Exec(`INSERT INTO catalog_takeovers(workspace_id, kind, at) VALUES(?,?,?)`, t.WorkspaceID, t.Kind, t.At); err != nil {
			return err
		}
	}
	for _, id := range s.SourceIDs {
		if _, err := tx.Exec(`DELETE FROM catalog_item_sources WHERE item_id=?`, id); err != nil {
			return err
		}
	}
	for _, source := range s.Sources {
		if _, err := tx.Exec(`INSERT INTO catalog_item_sources(item_id, path, set_at) VALUES(?,?,?)`, source.ItemID, source.Path, time.Now().Unix()); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (c *Catalog) ItemInfo(id int64) (ItemInfo, error) {
	var info ItemInfo
	var tools string
	err := c.db.QueryRow(`SELECT id, key, kind, name, tools FROM catalog_items WHERE id=?`, id).Scan(&info.ID, &info.Key, &info.Kind, &info.Name, &tools)
	if errors.Is(err, sql.ErrNoRows) {
		return info, ErrNotFound
	}
	if err != nil {
		return info, err
	}
	info.Tools, err = decodeTools(tools)
	return info, err
}

func (c *Catalog) WorkspaceInfo(id int64) (WorkspaceInfo, error) {
	var info WorkspaceInfo
	err := c.db.QueryRow(`SELECT id, key, name, remote FROM catalog_workspaces WHERE id=?`, id).Scan(&info.ID, &info.Key, &info.Name, &info.Remote)
	if errors.Is(err, sql.ErrNoRows) {
		return info, ErrNotFound
	}
	if err != nil {
		return info, err
	}
	info.Global = info.Key == "global"
	if info.Paths, err = c.WorkspacePaths(id); err != nil {
		return info, err
	}
	if info.Paths == nil {
		info.Paths = []string{}
	}
	return info, nil
}

func (c *Catalog) GlobalWorkspace() (int64, error) {
	return c.PutWorkspace(Workspace{Name: "Global"})
}

func (c *Catalog) LatestVersion(itemID int64) (int64, error) {
	var id sql.NullInt64
	if err := c.db.QueryRow(`SELECT MAX(id) FROM catalog_versions WHERE item_id=?`, itemID).Scan(&id); err != nil {
		return 0, err
	}
	if !id.Valid {
		return 0, ErrNotFound
	}
	return id.Int64, nil
}

func (c *Catalog) VersionOf(versionID int64) (int64, error) {
	var item int64
	err := c.db.QueryRow(`SELECT item_id FROM catalog_versions WHERE id=?`, versionID).Scan(&item)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return item, err
}

func (c *Catalog) VersionFiles(versionID int64) ([]File, error) {
	rows, err := c.db.Query(`SELECT f.path, f.mode, f.link, f.redacted, b.sha, b.size, b.absent, b.content
		FROM catalog_version_files f JOIN catalog_blobs b ON b.sha=f.blob_sha WHERE f.version_id=? ORDER BY f.path`, versionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []File
	for rows.Next() {
		var f File
		var redacted string
		var absent bool
		var content []byte
		if err := rows.Scan(&f.Path, &f.Mode, &f.Link, &redacted, &f.SHA, &f.Size, &absent, &content); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(redacted), &f.Redacted); err != nil {
			return nil, fmt.Errorf("version %d file %s: redacted: %w", versionID, f.Path, err)
		}
		f.Absent = absent
		if !absent {
			f.Content = nonNil(content)
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (c *Catalog) VersionByDigest(itemID int64, digest string) (int64, error) {
	var id int64
	err := c.db.QueryRow(`SELECT id FROM catalog_versions WHERE item_id=? AND digest=?`, itemID, digest).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return id, err
}

func (c *Catalog) BlobKnown(sha string) (bool, error) {
	var n int
	err := c.db.QueryRow(`SELECT COUNT(*) FROM catalog_blobs WHERE sha=?`, sha).Scan(&n)
	return n > 0, err
}
