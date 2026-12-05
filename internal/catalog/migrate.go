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

var migrations = []migration{{1, schemaV1}, {2, schemaV2}, {3, schemaV3}, {4, schemaV4}, {5, schemaV5}, {6, schemaV6}, {7, schemaV7}, {8, schemaV8}}

const schemaV6 = `
CREATE TABLE catalog_rule_blocks (
  id INTEGER PRIMARY KEY,
  placement_id INTEGER NOT NULL REFERENCES catalog_placements(id),
  tools TEXT NOT NULL DEFAULT '[]', target TEXT NOT NULL, key TEXT NOT NULL, block TEXT NOT NULL,
  created TEXT NOT NULL DEFAULT '' CHECK (created IN ('','eol','file')),
  active INTEGER NOT NULL DEFAULT 1,
  UNIQUE(placement_id, target, key));
CREATE UNIQUE INDEX catalog_rule_blocks_owner ON catalog_rule_blocks(target, key) WHERE active=1;
CREATE INDEX catalog_rule_blocks_placement ON catalog_rule_blocks(placement_id);
`

const schemaV7 = `
CREATE TABLE catalog_memory_lines (
  id INTEGER PRIMARY KEY,
  placement_id INTEGER NOT NULL REFERENCES catalog_placements(id),
  idx TEXT NOT NULL, file TEXT NOT NULL, line TEXT NOT NULL, after TEXT NOT NULL DEFAULT '',
  created INTEGER NOT NULL DEFAULT 0, active INTEGER NOT NULL DEFAULT 1,
  UNIQUE(placement_id, idx));
CREATE UNIQUE INDEX catalog_memory_lines_owner ON catalog_memory_lines(idx, file) WHERE active=1;
CREATE INDEX catalog_memory_lines_placement ON catalog_memory_lines(placement_id);
`

const schemaV8 = `
CREATE TABLE catalog_exclusions (
  id INTEGER PRIMARY KEY,
  item_id INTEGER NOT NULL REFERENCES catalog_items(id),
  workspace_id INTEGER NOT NULL REFERENCES catalog_workspaces(id),
  state TEXT NOT NULL CHECK (state IN ('active','inactive')),
  tools TEXT NOT NULL DEFAULT '[]', updated_at INTEGER NOT NULL,
  UNIQUE(item_id, workspace_id));
CREATE TABLE catalog_setting_entries (
  id INTEGER PRIMARY KEY,
  placement_id INTEGER REFERENCES catalog_placements(id),
  exclusion_id INTEGER REFERENCES catalog_exclusions(id),
  tool TEXT NOT NULL, config TEXT NOT NULL, setting TEXT NOT NULL, key TEXT NOT NULL,
  value TEXT NOT NULL,
  created TEXT NOT NULL DEFAULT '' CHECK (created IN ('','object','file')),
  active INTEGER NOT NULL DEFAULT 1,
  CHECK ((placement_id IS NULL) <> (exclusion_id IS NULL)));
CREATE UNIQUE INDEX catalog_setting_entries_owner ON catalog_setting_entries(config, setting, key) WHERE active=1;
CREATE INDEX catalog_setting_entries_placement ON catalog_setting_entries(placement_id);
CREATE INDEX catalog_setting_entries_exclusion ON catalog_setting_entries(exclusion_id);
CREATE TABLE catalog_exclusion_excludes (
  git_common TEXT NOT NULL, pattern TEXT NOT NULL,
  exclusion_id INTEGER NOT NULL REFERENCES catalog_exclusions(id),
  PRIMARY KEY(git_common, pattern, exclusion_id));
`

const schemaV5 = `
CREATE TABLE catalog_config_entries (
  id INTEGER PRIMARY KEY,
  placement_id INTEGER NOT NULL REFERENCES catalog_placements(id),
  tool TEXT NOT NULL, config TEXT NOT NULL, event TEXT NOT NULL, matcher TEXT NOT NULL DEFAULT '',
  entry TEXT NOT NULL,
  created TEXT NOT NULL DEFAULT '' CHECK (created IN ('','group','event','hooks','file')),
  active INTEGER NOT NULL DEFAULT 1,
  UNIQUE(placement_id, config, event, matcher, entry));
CREATE UNIQUE INDEX catalog_config_entries_owner ON catalog_config_entries(config, event, matcher, entry) WHERE active=1;
CREATE INDEX catalog_config_entries_placement ON catalog_config_entries(placement_id);
`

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

const schemaV4 = `
CREATE TABLE catalog_item_sources (
  item_id INTEGER PRIMARY KEY REFERENCES catalog_items(id), path TEXT NOT NULL, set_at INTEGER NOT NULL);
ALTER TABLE catalog_placements ADD COLUMN follow INTEGER NOT NULL DEFAULT 1;
`

const schemaV3 = `
CREATE TABLE catalog_placements (
  id INTEGER PRIMARY KEY, item_id INTEGER NOT NULL REFERENCES catalog_items(id),
  workspace_id INTEGER NOT NULL REFERENCES catalog_workspaces(id),
  state TEXT NOT NULL CHECK (state IN ('active','inactive')),
  version_id INTEGER NOT NULL REFERENCES catalog_versions(id),
  tools TEXT NOT NULL DEFAULT '[]', updated_at INTEGER NOT NULL,
  UNIQUE(item_id, workspace_id));
CREATE TABLE catalog_projections (
  path TEXT PRIMARY KEY, placement_id INTEGER NOT NULL REFERENCES catalog_placements(id),
  root TEXT NOT NULL, location TEXT NOT NULL,
  type TEXT NOT NULL CHECK (type IN ('file','link','dir')),
  sha TEXT NOT NULL DEFAULT '', mode INTEGER NOT NULL DEFAULT 0, link TEXT NOT NULL DEFAULT '',
  written_at INTEGER NOT NULL);
CREATE INDEX catalog_projections_placement ON catalog_projections(placement_id);
CREATE TABLE catalog_excludes (
  git_common TEXT NOT NULL, pattern TEXT NOT NULL,
  placement_id INTEGER NOT NULL REFERENCES catalog_placements(id),
  PRIMARY KEY(git_common, pattern, placement_id));
CREATE TABLE catalog_takeovers (
  workspace_id INTEGER NOT NULL REFERENCES catalog_workspaces(id), kind TEXT NOT NULL, at INTEGER NOT NULL,
  PRIMARY KEY(workspace_id, kind));
CREATE TABLE catalog_backup_runs (
  run TEXT PRIMARY KEY, action TEXT NOT NULL, dir TEXT NOT NULL, request TEXT NOT NULL DEFAULT '{}',
  db_before TEXT NOT NULL DEFAULT '{}', db_after TEXT NOT NULL DEFAULT '{}', created_at INTEGER NOT NULL, finished_at INTEGER NOT NULL DEFAULT 0,
  restored_by TEXT NOT NULL DEFAULT '');
CREATE TABLE catalog_backups (
  run TEXT NOT NULL REFERENCES catalog_backup_runs(run), seq INTEGER NOT NULL, path TEXT NOT NULL,
  before_type TEXT NOT NULL CHECK (before_type IN ('file','link','dir','absent')),
  backup_path TEXT NOT NULL DEFAULT '', before_hash TEXT NOT NULL DEFAULT '',
  anchor TEXT NOT NULL DEFAULT '', anchor_real TEXT NOT NULL DEFAULT '',
  after_type TEXT NOT NULL DEFAULT '', after_hash TEXT NOT NULL DEFAULT '',
  PRIMARY KEY(run, seq), UNIQUE(run, path));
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
