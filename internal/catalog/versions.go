package catalog

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
)

type File struct {
	Path     string
	Mode     uint32
	Content  []byte
	Link     string
	Redacted []string
	SHA      string
	Size     int64
	Absent   bool
}

type Origin struct {
	SourceID                          int64
	Path, Workspace, Remote, RepoPath string
}

type NewVersion struct {
	Key, Kind, Name, Description string
	Tools                        []string
	Files                        []File
	Notes                        []string
	Origin                       Origin
}

type Ref struct {
	ItemID, VersionID   int64
	NewItem, NewVersion bool
}

type VersionInfo struct {
	ID      int64
	Digest  string
	Origins int
}

type Scope struct {
	Global       bool
	Remote       string // repo remote of the project, "" when none
	WorkspaceKey string // WorkspaceKey(path, remote) of the project
	RelPath      string // slash path of the file relative to the repo / workspace root
}

var toolFolders = []string{".claude", ".codex", ".cursor", ".agents"}

func ItemKey(kind, name string, s Scope) string {
	switch {
	case s.Global:
		return kind + ":" + name
	case s.Remote != "":
		return "repo:" + s.Remote + ":" + toolless(s.RelPath)
	case s.WorkspaceKey != "":
		return s.WorkspaceKey + ":" + toolless(s.RelPath)
	}
	return ""
}

func toolless(rel string) string {
	if first, rest, ok := strings.Cut(rel, "/"); ok && slices.Contains(toolFolders, first) {
		return rest
	}
	return rel
}

func (c *Catalog) PutVersion(v NewVersion) (Ref, error) {
	if err := v.check(); err != nil {
		return Ref{}, err
	}
	tx, err := c.db.Begin()
	if err != nil {
		return Ref{}, err
	}
	defer tx.Rollback()
	var ref Ref
	if ref.ItemID, ref.NewItem, err = upsertItem(tx, v); err != nil {
		return Ref{}, err
	}
	files := slices.Clone(v.Files)
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	shas := make([]string, len(files))
	redacted := make([]string, len(files))
	for i, f := range files {
		shas[i] = f.blobSHA()
		size := int64(len(f.Content))
		if f.Absent {
			size = f.Size
		}
		if _, err := tx.Exec(`INSERT INTO catalog_blobs(sha, size, content, absent) VALUES(?,?,?,?)
			ON CONFLICT(sha) DO UPDATE SET content=excluded.content, size=excluded.size, absent=0
			WHERE catalog_blobs.absent=1 AND excluded.absent=0`, shas[i], size, nonNil(f.Content), f.Absent); err != nil {
			return Ref{}, err
		}
		rules := sortedRules(f.Redacted)
		asJSON, _ := json.Marshal(rules)
		redacted[i] = string(asJSON)
	}
	digest := Digest(files)
	err = tx.QueryRow(`SELECT id FROM catalog_versions WHERE item_id=? AND digest=?`, ref.ItemID, digest).Scan(&ref.VersionID)
	if err == sql.ErrNoRows {
		notes := v.Notes
		if notes == nil {
			notes = []string{}
		}
		encoded, err := json.Marshal(notes)
		if err != nil {
			return Ref{}, err
		}
		res, err := tx.Exec(`INSERT INTO catalog_versions(item_id, digest, created_at, notes) VALUES(?,?,?,?)`, ref.ItemID, digest, time.Now().Unix(), string(encoded))
		if err != nil {
			return Ref{}, err
		}
		if ref.VersionID, err = res.LastInsertId(); err != nil {
			return Ref{}, err
		}
		ref.NewVersion = true
		for i, f := range files {
			if _, err := tx.Exec(`INSERT INTO catalog_version_files(version_id, path, mode, blob_sha, link, redacted) VALUES(?,?,?,?,?,?)`,
				ref.VersionID, f.Path, f.Mode, shas[i], f.Link, redacted[i]); err != nil {
				return Ref{}, err
			}
		}
	} else if err != nil {
		return Ref{}, err
	}
	o := v.Origin
	if _, err := tx.Exec(`INSERT OR IGNORE INTO catalog_origins(version_id, source_id, path, workspace, remote, repo_path) VALUES(?,?,?,?,?,?)`,
		ref.VersionID, o.SourceID, o.Path, o.Workspace, o.Remote, o.RepoPath); err != nil {
		return Ref{}, err
	}
	return ref, tx.Commit()
}

func (v NewVersion) check() error {
	switch {
	case v.Key == "":
		return errors.New("put version: empty item key")
	case len(v.Files) == 0:
		return fmt.Errorf("put version %s: no files", v.Key)
	case v.Origin.SourceID <= 0:
		return fmt.Errorf("put version %s: source id %d", v.Key, v.Origin.SourceID)
	}
	seen := make(map[string]bool, len(v.Files))
	for _, f := range v.Files {
		if seen[f.Path] {
			return fmt.Errorf("put version %s: duplicate file path %q", v.Key, f.Path)
		}
		seen[f.Path] = true
		switch {
		case f.Absent:
			decoded, err := hex.DecodeString(f.SHA)
			if len(f.SHA) != 64 || len(decoded) != 32 || err != nil || f.Content != nil || f.Size < 0 {
				return fmt.Errorf("put version %s: absent file %q needs a valid sha256, nonnegative size and no content", v.Key, f.Path)
			}
		case f.SHA != "" && f.SHA != sha(f.Content):
			return fmt.Errorf("put version %s: %q does not match its sha256", v.Key, f.Path)
		}
	}
	return nil
}

func (f File) blobSHA() string {
	if f.Absent {
		return f.SHA
	}
	return sha(f.Content)
}

func Digest(files []File) string {
	sorted := slices.Clone(files)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })
	var manifest strings.Builder
	for _, f := range sorted {
		fmt.Fprintf(&manifest, "%s\x00%s\x00%s\x00%s\x00%s\x00", f.Path, modeClass(f.Mode), f.blobSHA(), f.Link, strings.Join(sortedRules(f.Redacted), ","))
	}
	return sha([]byte(manifest.String()))
}

func sortedRules(rules []string) []string {
	out := slices.Sorted(slices.Values(rules))
	if out == nil {
		return []string{}
	}
	return out
}

func nonNil(content []byte) []byte {
	if content == nil {
		return []byte{}
	}
	return content
}

func modeClass(mode uint32) string {
	if mode&0o111 != 0 {
		return "755"
	}
	return "644"
}

func upsertItem(tx *sql.Tx, v NewVersion) (int64, bool, error) {
	var id int64
	var toolsJSON, description string
	err := tx.QueryRow(`SELECT id, tools, description FROM catalog_items WHERE key=?`, v.Key).Scan(&id, &toolsJSON, &description)
	var tools []string
	if err == nil {
		if err := json.Unmarshal([]byte(toolsJSON), &tools); err != nil {
			return 0, false, fmt.Errorf("item %s: stored tools: %w", v.Key, err)
		}
	} else if err != sql.ErrNoRows {
		return 0, false, err
	}
	for _, tool := range v.Tools {
		if !slices.Contains(tools, tool) {
			tools = append(tools, tool)
		}
	}
	slices.Sort(tools)
	if tools == nil {
		tools = []string{}
	}
	merged, _ := json.Marshal(tools)
	if v.Description != "" {
		description = v.Description
	}
	if err == sql.ErrNoRows {
		res, err := tx.Exec(`INSERT INTO catalog_items(key, kind, name, description, tools) VALUES(?,?,?,?,?)`, v.Key, v.Kind, v.Name, description, string(merged))
		if err != nil {
			return 0, false, err
		}
		id, err = res.LastInsertId()
		return id, true, err
	}
	_, err = tx.Exec(`UPDATE catalog_items SET tools=?, description=? WHERE id=?`, string(merged), description, id)
	return id, false, err
}

func (c *Catalog) Versions(itemID int64) ([]VersionInfo, error) {
	rows, err := c.db.Query(`SELECT v.id, v.digest, COUNT(o.version_id) FROM catalog_versions v
		LEFT JOIN catalog_origins o ON o.version_id = v.id WHERE v.item_id=? GROUP BY v.id ORDER BY v.id`, itemID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []VersionInfo
	for rows.Next() {
		var v VersionInfo
		if err := rows.Scan(&v.ID, &v.Digest, &v.Origins); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func sha(b []byte) string { sum := sha256.Sum256(b); return hex.EncodeToString(sum[:]) }
