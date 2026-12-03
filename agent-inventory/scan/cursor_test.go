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
