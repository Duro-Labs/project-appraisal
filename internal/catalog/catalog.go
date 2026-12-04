package catalog

import (
	"database/sql"
	"encoding/json"
	"time"
)

const schemaV1 = `
CREATE TABLE IF NOT EXISTS catalog_sources (
  id INTEGER PRIMARY KEY, kind TEXT NOT NULL, label TEXT NOT NULL, host TEXT NOT NULL DEFAULT '',
  user TEXT NOT NULL DEFAULT '', path TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS catalog_workspaces (
  id INTEGER PRIMARY KEY, key TEXT NOT NULL UNIQUE, remote TEXT NOT NULL DEFAULT '', name TEXT NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS catalog_workspace_paths (
  path TEXT PRIMARY KEY, workspace_id INTEGER NOT NULL REFERENCES catalog_workspaces(id));
CREATE TABLE IF NOT EXISTS catalog_items (
  id INTEGER PRIMARY KEY, key TEXT NOT NULL UNIQUE, kind TEXT NOT NULL, name TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '', tools TEXT NOT NULL DEFAULT '[]');
CREATE TABLE IF NOT EXISTS catalog_blobs (
  sha TEXT PRIMARY KEY, size INTEGER NOT NULL, content BLOB NOT NULL);
CREATE TABLE IF NOT EXISTS catalog_versions (
  id INTEGER PRIMARY KEY, item_id INTEGER NOT NULL REFERENCES catalog_items(id), digest TEXT NOT NULL,
  created_at INTEGER NOT NULL, UNIQUE(item_id, digest));
CREATE TABLE IF NOT EXISTS catalog_version_files (
  version_id INTEGER NOT NULL REFERENCES catalog_versions(id), path TEXT NOT NULL, mode INTEGER NOT NULL,
  blob_sha TEXT NOT NULL REFERENCES catalog_blobs(sha), link TEXT NOT NULL DEFAULT '',
  redacted TEXT NOT NULL DEFAULT '[]', PRIMARY KEY(version_id, path));
CREATE TABLE IF NOT EXISTS catalog_origins (
  version_id INTEGER NOT NULL REFERENCES catalog_versions(id), source_id INTEGER NOT NULL REFERENCES catalog_sources(id),
  path TEXT NOT NULL, workspace TEXT NOT NULL DEFAULT '', remote TEXT NOT NULL DEFAULT '', repo_path TEXT NOT NULL DEFAULT '',
  PRIMARY KEY(version_id, source_id, path));
`

type Catalog struct{ db *sql.DB }

func (c *Catalog) DB() *sql.DB { return c.db }

type Source struct{ Kind, Label, Host, User, Path string }

type Workspace struct{ Path, Remote, Name string }

func Open(db *sql.DB) (*Catalog, error) {
	if err := migrate(db); err != nil {
		return nil, err
	}
	return &Catalog{db: db}, nil
}

func (c *Catalog) AddSource(s Source) (int64, error) {
	now := time.Now().Unix()
	if _, err := c.db.Exec(`INSERT INTO catalog_sources(kind, label, host, user, path, created_at, updated_at) VALUES(?,?,?,?,?,?,?)
		ON CONFLICT(kind, label, host, user, path) DO UPDATE SET updated_at=excluded.updated_at`,
		s.Kind, s.Label, s.Host, s.User, s.Path, now, now); err != nil {
		return 0, err
	}
	var id int64
	err := c.db.QueryRow(`SELECT id FROM catalog_sources WHERE kind=? AND label=? AND host=? AND user=? AND path=?`,
		s.Kind, s.Label, s.Host, s.User, s.Path).Scan(&id)
	return id, err
}

func (c *Catalog) SetSourceCounts(id int64, counts map[string]int) error {
	encoded, err := json.Marshal(counts)
	if err != nil {
		return err
	}
	_, err = c.db.Exec(`UPDATE catalog_sources SET counts=? WHERE id=?`, string(encoded), id)
	return err
}

func WorkspaceKey(path, remote string) string {
	switch {
	case remote != "":
		return remote
	case path == "":
		return "global"
	}
	return "path:" + path
}

func (c *Catalog) PutWorkspace(w Workspace) (int64, error) {
	tx, err := c.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO catalog_workspaces(key, remote, name) VALUES(?,?,?)
		ON CONFLICT(key) DO UPDATE SET name = CASE WHEN excluded.name != '' THEN excluded.name ELSE name END`,
		WorkspaceKey(w.Path, w.Remote), w.Remote, w.Name); err != nil {
		return 0, err
	}
	var id int64
	if err := tx.QueryRow(`SELECT id FROM catalog_workspaces WHERE key=?`, WorkspaceKey(w.Path, w.Remote)).Scan(&id); err != nil {
		return 0, err
	}
	if w.Path != "" {
		if _, err := tx.Exec(`INSERT INTO catalog_workspace_paths(path, workspace_id) VALUES(?,?)
			ON CONFLICT(path) DO UPDATE SET workspace_id = excluded.workspace_id`, w.Path, id); err != nil {
			return 0, err
		}
	}
	return id, tx.Commit()
}

func (c *Catalog) WorkspacePaths(id int64) ([]string, error) {
	rows, err := c.db.Query(`SELECT path FROM catalog_workspace_paths WHERE workspace_id=? ORDER BY path`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			return nil, err
		}
		out = append(out, path)
	}
	return out, rows.Err()
}
