package scan

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestCursorGlobalAndProjectFiles(t *testing.T) {
	root := t.TempDir()
	cursor, ws := filepath.Join(root, "cursor"), filepath.Join(root, "proj")
	write(t, filepath.Join(cursor, "skills", "mine", "SKILL.md"), "mine")
	write(t, filepath.Join(cursor, "skills-cursor", "create-rule", "SKILL.md"), "shipped")
	write(t, filepath.Join(cursor, "hooks.json"), `{"version":1,"hooks":{"afterFileEdit":[{"command":"./hooks/fmt.sh"}]}}`)
	write(t, filepath.Join(cursor, "hooks", "fmt.sh"), "#!/bin/sh\n")
	write(t, filepath.Join(cursor, "hooks", "unused.sh"), "#!/bin/sh\n")
	write(t, filepath.Join(ws, ".cursor", "rules", "ts.mdc"), "---\nalwaysApply: true\n---\nuse ts")
	write(t, filepath.Join(ws, ".cursor", "rules", "api", "RULE.md"), "api rule")
	write(t, filepath.Join(ws, ".cursor", "skills", "local", "SKILL.md"), "local")
	write(t, filepath.Join(ws, ".cursor", "hooks.json"), `{"version":1,"hooks":{}}`)
	items, err := List(Config{CursorHome: cursor, Workspaces: []string{ws}})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Item{}
	for _, item := range items {
		got[item.Kind+":"+item.Name] = item
		got[item.Path] = item
	}
	if s := got["skill:mine"]; s.Provider != "Cursor" || !s.Global || s.Builtin != "" {
		t.Fatalf("user skill = %+v", s)
	}
	if s := got["skill:create-rule"]; s.Builtin != "Cursor" {
		t.Fatalf("shipped skill = %+v", s)
	}
	if h := got["hook:fmt.sh"]; !slices.Equal(h.RunBy, []string{"Cursor"}) || h.Off != "" {
		t.Fatalf("run hook = %+v", h)
	}
	if h := got["hook:unused.sh"]; h.Off == "" {
		t.Fatalf("unused hook must be off: %+v", h)
	}
	if r := got["rule:ts.mdc"]; r.Provider != "Cursor" || r.Scope != ws {
		t.Fatalf("mdc rule = %+v", r)
	}
	if r := got["rule:RULE.md"]; r.Provider != "Cursor" {
		t.Fatalf("nested rule = %+v", r)
	}
	if s := got["skill:local"]; s.Provider != "Cursor" || s.Global {
		t.Fatalf("project skill = %+v", s)
	}
	if h := got[filepath.Join(ws, ".cursor", "hooks.json")]; h.Provider != "Cursor" || h.Global || h.Off == "" {
		t.Fatalf("empty project hook config = %+v", h)
	}
}

func TestCursorWorkspacesFromStorageAndProjects(t *testing.T) {
	root := t.TempDir()
	user := filepath.Join(root, "Cursor", "User")
	single, multiA, multiB, named := filepath.Join(root, "single"), filepath.Join(root, "multi", "a"), filepath.Join(root, "b"), filepath.Join(root, "named_dir")
	for _, dir := range []string{single, multiA, multiB, named} {
		write(t, filepath.Join(dir, "README"), "")
	}
	wsFile := filepath.Join(root, "multi", "team.code-workspace")
	write(t, wsFile, `{"folders":[{"path":"a"},{"path":"`+multiB+`"}]}`)
	write(t, filepath.Join(user, "workspaceStorage", "1", "workspace.json"), `{"folder":"file://`+single+`"}`)
	write(t, filepath.Join(user, "workspaceStorage", "2", "workspace.json"), `{"workspace":"file://`+wsFile+`"}`)
	write(t, filepath.Join(user, "workspaceStorage", "3", "workspace.json"), `{"folder":"file:///gone/away"}`)
	cursor := filepath.Join(root, "cursorhome")
	write(t, filepath.Join(cursor, "projects", claudeProjectName(named)[1:], "agent-transcripts", "x.jsonl"), "{}")
	write(t, filepath.Join(cursor, "projects", "1785696816763", "canvases", "x"), "")
	got := CursorWorkspaces(cursor, []string{user, filepath.Join(root, "missing")})
	want := []string{filepath.Join(root, "b"), multiA, named, single}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("workspaces = %v, want %v", got, want)
	}
}
