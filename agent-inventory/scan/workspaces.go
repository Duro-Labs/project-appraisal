package scan

import (
	"bufio"
	"database/sql"
	"encoding/json"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	_ "modernc.org/sqlite"
)

const maxCwdLines = 400

type SessionHomes struct {
	ClaudeProjects, CodexHome, HermesHome, CursorHome string
	CursorUserDirs                                    []string
}

// SessionWorkspaces lists every working directory recorded in local Claude, Codex and Hermes sessions, plus the folders Cursor opened.
func SessionWorkspaces(h SessionHomes) []string {
	seen := map[string]bool{}
	keep := func(cwd string) {
		if cwd != "" && filepath.IsAbs(cwd) {
			seen[filepath.Clean(cwd)] = true
		}
	}
	walkFiles(h.ClaudeProjects, func(path string) bool { return strings.HasSuffix(path, ".jsonl") }, func(path string) {
		keep(firstCwd(path, func(line []byte) string {
			var rec struct {
				Cwd string `json:"cwd"`
			}
			json.Unmarshal(line, &rec)
			return rec.Cwd
		}))
	})
	for _, sub := range []string{"sessions", "archived_sessions"} {
		walkFiles(under(h.CodexHome, sub), func(path string) bool {
			return strings.HasPrefix(filepath.Base(path), "rollout-") && strings.HasSuffix(path, ".jsonl")
		}, func(path string) {
			keep(firstCwd(path, func(line []byte) string {
				var rec struct {
					Payload struct {
						Cwd string `json:"cwd"`
					} `json:"payload"`
				}
				json.Unmarshal(line, &rec)
				return rec.Payload.Cwd
			}))
		})
	}
	dbs := glob(under(h.HermesHome, "profiles", "*", "state.db"))
	if db := under(h.HermesHome, "state.db"); db != "" {
		dbs = append(dbs, db)
	}
	for _, db := range dbs {
		for _, cwd := range hermesCwds(db) {
			keep(cwd)
		}
	}
	for _, dir := range glob(under(h.ClaudeProjects, "*")) {
		keep(ResolveProjectName(filepath.Base(dir)))
	}
	for _, dir := range CursorWorkspaces(h.CursorHome, h.CursorUserDirs) {
		seen[dir] = true
	}
	out := make([]string, 0, len(seen))
	for cwd := range seen {
		out = append(out, cwd)
	}
	slices.Sort(out)
	return out
}

// CursorUserDirs lists where Cursor may keep its User folder: the XDG config dir and ~/.config, which differ when XDG_CONFIG_HOME is set.
func CursorUserDirs(home string) []string {
	var dirs []string
	if config, err := os.UserConfigDir(); err == nil {
		dirs = append(dirs, filepath.Join(config, "Cursor", "User"))
	}
	if fallback := filepath.Join(home, ".config", "Cursor", "User"); !slices.Contains(dirs, fallback) {
		dirs = append(dirs, fallback)
	}
	return dirs
}

// CursorWorkspaces lists folders Cursor opened: workspaceStorage entries (single folders and multi-root workspace files) and ~/.cursor/projects names.
func CursorWorkspaces(cursorHome string, userDirs []string) []string {
	seen := map[string]bool{}
	keep := func(dir string) {
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			seen[filepath.Clean(dir)] = true
		}
	}
	for _, user := range userDirs {
		for _, file := range glob(filepath.Join(user, "workspaceStorage", "*", "workspace.json")) {
			var entry struct{ Folder, Workspace string }
			body, err := os.ReadFile(file)
			if err != nil || json.Unmarshal(body, &entry) != nil {
				continue
			}
			if entry.Folder != "" {
				keep(fileURLPath(entry.Folder))
			}
			if entry.Workspace != "" {
				for _, dir := range workspaceFolders(fileURLPath(entry.Workspace)) {
					keep(dir)
				}
			}
		}
	}
	for _, dir := range glob(under(cursorHome, "projects", "*")) {
		if found := ResolveProjectName("-" + filepath.Base(dir)); found != "" {
			keep(found)
		}
	}
	out := make([]string, 0, len(seen))
	for dir := range seen {
		out = append(out, dir)
	}
	slices.Sort(out)
	return out
}

func fileURLPath(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.Scheme == "file" {
		return u.Path
	}
	return ""
}

func workspaceFolders(file string) []string {
	var ws struct {
		Folders []struct {
			Path string `json:"path"`
		} `json:"folders"`
	}
	body, err := os.ReadFile(file)
	if file == "" || err != nil || json.Unmarshal(body, &ws) != nil {
		return nil
	}
	var out []string
	for _, folder := range ws.Folders {
		path := folder.Path
		if !filepath.IsAbs(path) {
			path = filepath.Join(filepath.Dir(file), path)
		}
		out = append(out, path)
	}
	return out
}

// ResolveProjectName finds the existing folder a ~/.claude/projects entry was named after; the name outlives pruned transcripts.
func ResolveProjectName(name string) string {
	var find func(dir, rest string) string
	find = func(dir, rest string) string {
		if rest == "" {
			return dir
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return ""
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			part := claudeProjectName(e.Name())
			if after, ok := strings.CutPrefix(rest, part); ok && (after == "" || after[0] == '-') {
				if found := find(filepath.Join(dir, e.Name()), strings.TrimPrefix(after, "-")); found != "" {
					return found
				}
			}
		}
		return ""
	}
	rest, ok := strings.CutPrefix(name, "-")
	if !ok || rest == "" {
		return ""
	}
	return find(string(filepath.Separator), rest)
}

func walkFiles(root string, match func(string) bool, visit func(string)) {
	if root == "" {
		return
	}
	filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && match(path) {
			visit(path)
		}
		return nil
	})
}

func firstCwd(path string, extract func([]byte) string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 1<<20), 64<<20)
	for lines := 0; lines < maxCwdLines && scanner.Scan(); lines++ {
		if !strings.Contains(scanner.Text(), `"cwd"`) {
			continue
		}
		if cwd := extract(scanner.Bytes()); cwd != "" {
			return cwd
		}
	}
	return ""
}

func hermesCwds(path string) []string {
	if _, err := os.Stat(path); err != nil {
		return nil
	}
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil
	}
	defer db.Close()
	rows, err := db.Query(`SELECT DISTINCT cwd FROM sessions WHERE cwd IS NOT NULL AND cwd != ''`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var cwd string
		if rows.Scan(&cwd) == nil {
			out = append(out, cwd)
		}
	}
	return out
}

var skipDirs = map[string]bool{"node_modules": true, "vendor": true, ".git": true, ".cache": true, "dist": true, "build": true, "target": true}

// ScanRepos finds git repos under root down to depth levels, without descending into a repo or dependency dirs.
func ScanRepos(root string, depth int) []string {
	var out []string
	var walk func(dir string, level int)
	walk = func(dir string, level int) {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			out = append(out, dir)
			return
		}
		if level >= depth {
			return
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			if e.IsDir() && !skipDirs[e.Name()] {
				walk(filepath.Join(dir, e.Name()), level+1)
			}
		}
	}
	walk(filepath.Clean(root), 0)
	slices.Sort(out)
	return out
}
