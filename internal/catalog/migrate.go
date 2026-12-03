package catalog

import (
	"database/sql"
	"fmt"
	"time"
)

type migration struct {
	version int
	sql     string
}

var migrations = []migration{{1, schemaV1}, {2, schemaV2}}

const schemaV2 = `
ALTER TABLE catalog_sources ADD COLUMN counts TEXT NOT NULL DEFAULT '{}';
ALTER TABLE catalog_sources ADD COLUMN updated_at INTEGER NOT NULL DEFAULT 0;
UPDATE OR IGNORE catalog_origins SET source_id = (
  SELECT MIN(c.id) FROM catalog_sources s JOIN catalog_sources c
    ON c.kind=s.kind AND c.label=s.label AND c.host=s.host AND c.user=s.user AND c.path=s.path
  WHERE s.id=catalog_origins.source_id
);
DELETE FROM catalog_origins WHERE source_id IN (
  SELECT s.id FROM catalog_sources s JOIN catalog_sources c
    ON c.kind=s.kind AND c.label=s.label AND c.host=s.host AND c.user=s.user AND c.path=s.path AND c.id<s.id
);
DELETE FROM catalog_sources WHERE id IN (
  SELECT s.id FROM catalog_sources s JOIN catalog_sources c
    ON c.kind=s.kind AND c.label=s.label AND c.host=s.host AND c.user=s.user AND c.path=s.path AND c.id<s.id
);
CREATE UNIQUE INDEX catalog_sources_identity ON catalog_sources(kind, label, host, user, path);
ALTER TABLE catalog_blobs ADD COLUMN absent INTEGER NOT NULL DEFAULT 0;
ALTER TABLE catalog_versions ADD COLUMN notes TEXT NOT NULL DEFAULT '[]';
CREATE INDEX catalog_origins_workspace ON catalog_origins(workspace);
CREATE TABLE catalog_findings (
  source_id INTEGER NOT NULL REFERENCES catalog_sources(id), path TEXT NOT NULL, part TEXT NOT NULL DEFAULT '',
  workspace_id INTEGER REFERENCES catalog_workspaces(id), kind TEXT NOT NULL, tool TEXT NOT NULL DEFAULT '',
  name TEXT NOT NULL, builtin TEXT NOT NULL DEFAULT '', digest TEXT NOT NULL DEFAULT '',
  item_id INTEGER REFERENCES catalog_items(id), version_id INTEGER REFERENCES catalog_versions(id),
  reason TEXT NOT NULL DEFAULT '', PRIMARY KEY(source_id, path, part));
CREATE INDEX catalog_findings_workspace ON catalog_findings(workspace_id);
CREATE INDEX catalog_findings_item ON catalog_findings(item_id);
CREATE TABLE catalog_hook_bindings (
  item_id INTEGER NOT NULL REFERENCES catalog_items(id), source_id INTEGER NOT NULL REFERENCES catalog_sources(id),
  tool TEXT NOT NULL, workspace TEXT NOT NULL, config TEXT NOT NULL, event TEXT NOT NULL,
  matcher TEXT NOT NULL DEFAULT '', entry TEXT NOT NULL,
  PRIMARY KEY(item_id, source_id, tool, workspace, config, event, matcher, entry));
`

func migrate(db *sql.DB) error {
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS catalog_migrations (version INTEGER PRIMARY KEY, applied_at INTEGER NOT NULL)`); err != nil {
		return err
	}
	for _, m := range migrations {
		if err := apply(db, m); err != nil {
			return fmt.Errorf("catalog migration %d: %w", m.version, err)
		}
	}
	return nil
}

func apply(db *sql.DB, m migration) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`INSERT OR IGNORE INTO catalog_migrations(version, applied_at) VALUES(?, ?)`, m.version, time.Now().Unix())
	if err != nil {
		return err
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return nil
	}
	if _, err := tx.Exec(m.sql); err != nil {
		return err
	}
	return tx.Commit()
}
