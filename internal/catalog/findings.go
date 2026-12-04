package catalog

import (
	"database/sql"
	"fmt"
)

type Finding struct {
	Path, Part                                string
	WorkspaceID                               int64
	Kind, Tool, Name, Builtin, Digest, Reason string
	ItemID, VersionID                         int64
}

type HookBinding struct {
	ItemID                                         int64
	Tool, Workspace, Config, Event, Matcher, Entry string
}

func (c *Catalog) ReplaceFindings(sourceID int64, findings []Finding) error {
	tx, err := c.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM catalog_findings WHERE source_id=?`, sourceID); err != nil {
		return err
	}
	for _, f := range findings {
		if f.VersionID == 0 && f.Reason == "" && f.Builtin == "" {
			return fmt.Errorf("finding %s %s: no version, reason or builtin", f.Path, f.Part)
		}
		if _, err := tx.Exec(`INSERT INTO catalog_findings(source_id, path, part, workspace_id, kind, tool, name, builtin, digest, item_id, version_id, reason)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, sourceID, f.Path, f.Part, nullID(f.WorkspaceID), f.Kind, f.Tool, f.Name, f.Builtin, f.Digest,
			nullID(f.ItemID), nullID(f.VersionID), f.Reason); err != nil {
			return fmt.Errorf("finding %s %s: %w", f.Path, f.Part, err)
		}
	}
	return tx.Commit()
}

func (c *Catalog) ReplaceHookBindings(sourceID int64, bindings []HookBinding) error {
	tx, err := c.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM catalog_hook_bindings WHERE source_id=?`, sourceID); err != nil {
		return err
	}
	for _, b := range bindings {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO catalog_hook_bindings(item_id, source_id, tool, workspace, config, event, matcher, entry)
			VALUES(?,?,?,?,?,?,?,?)`, b.ItemID, sourceID, b.Tool, b.Workspace, b.Config, b.Event, b.Matcher, b.Entry); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func nullID(id int64) sql.NullInt64 {
	return sql.NullInt64{Int64: id, Valid: id > 0}
}

func (c *Catalog) FindingPaths(sourceID int64) (map[string]bool, error) {
	rows, err := c.db.Query(`SELECT DISTINCT path FROM catalog_findings WHERE source_id=?`, sourceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			return nil, err
		}
		out[path] = true
	}
	return out, rows.Err()
}

func (c *Catalog) BuiltinNames(kind string) (map[string]bool, error) {
	rows, err := c.db.Query(`SELECT DISTINCT f.name FROM catalog_findings f JOIN catalog_sources s ON s.id=f.source_id AND s.kind='scan'
		WHERE f.kind=? AND f.builtin<>''`, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out[name] = true
	}
	return out, rows.Err()
}
