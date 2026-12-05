package environment

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"appraisal/internal/api"
	"appraisal/internal/backup"
	"appraisal/internal/catalog"
	"appraisal/internal/envfs"
	"appraisal/internal/locations"
	"appraisal/internal/store"
)

var testTable = locations.Table{Locations: []locations.Location{
	{ID: "claude", Kind: "skill", Scope: "global", Dir: "{claude}/skills", Tools: []string{"Claude", "Cursor"}, Confirmed: true},
	{ID: "codex", Kind: "skill", Scope: "global", Dir: "{codex}/skills", Tools: []string{"Codex", "Cursor"}, Confirmed: true},
	{ID: "agents", Kind: "skill", Scope: "global", Dir: "{agents}/skills", Tools: []string{"Codex"}, Confirmed: true},
	{ID: "cursor", Kind: "skill", Scope: "global", Dir: "{cursor}/skills", Tools: []string{"Cursor"}, Confirmed: true},
	{ID: "hermes", Kind: "skill", Scope: "global", Dir: "{agents}/hermes-skills", Tools: []string{"Hermes"}, Confirmed: true},
	{ID: "p-claude", Kind: "skill", Scope: "project", Dir: "{ws}/.claude/skills", Tools: []string{"Claude", "Cursor"}, Confirmed: true},
	{ID: "p-agents", Kind: "skill", Scope: "project", Dir: "{ws}/.agents/skills", Tools: []string{"Codex"}, Confirmed: true},
	{ID: "p-cursor", Kind: "skill", Scope: "project", Dir: "{ws}/.cursor/skills", Tools: []string{"Cursor"}, Confirmed: true},
	{ID: "p-hermes", Kind: "skill", Scope: "project", Dir: "{ws}/.hermes/skills", Tools: []string{"Hermes"}, Confirmed: true},
	{ID: "p-cursor-rule", Kind: "rule", Scope: "project", Dir: "{ws}/.cursor/rules", Tools: []string{"Cursor"}, Confirmed: true},
}}

type fixture struct {
	t      *testing.T
	home   string
	homes  locations.Homes
	c      *catalog.Catalog
	env    *Env
	src    int64
	global int64
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	home := t.TempDir()
	homes := locations.Homes{Claude: filepath.Join(home, ".claude"), Codex: filepath.Join(home, ".codex"), Cursor: filepath.Join(home, ".cursor"), Agents: filepath.Join(home, ".agents")}
	for _, dir := range []string{homes.Claude, homes.Codex, homes.Cursor, homes.Agents} {
		if err := os.MkdirAll(filepath.Join(dir, "skills"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "appraisal.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	c, err := catalog.Open(st.DB())
	if err != nil {
		t.Fatal(err)
	}
	src, err := c.AddSource(catalog.Source{Kind: "scan", Label: "this machine", Host: "h"})
	if err != nil {
		t.Fatal(err)
	}
	global, err := c.GlobalWorkspace()
	if err != nil {
		t.Fatal(err)
	}
	env := &Env{Catalog: c, Backups: backup.Store{Root: filepath.Join(t.TempDir(), "backups"), Catalog: c}, Table: testTable, Homes: homes, Host: "h"}
	return &fixture{t: t, home: home, homes: homes, c: c, env: env, src: src, global: global}
}

func releaseNotesFiles() []catalog.File {
	return []catalog.File{
		{Path: "SKILL.md", Mode: 0o644, Content: []byte("---\ndescription: Draft release notes\n---\n# Release notes\n")},
		{Path: "scripts/collect.sh", Mode: 0o755, Content: []byte("#!/bin/sh\ngit log --oneline\n")},
		{Path: "notes/private.txt", Mode: 0o600, Content: []byte("local only\n")},
		{Path: "REFERENCE.md", Mode: 0o644, Content: []byte("# Shared reference\n"), Link: "../shared/REFERENCE.md"},
	}
}

func (f *fixture) skill(name string, files ...catalog.File) catalog.Ref {
	f.t.Helper()
	ref, err := f.c.PutVersion(catalog.NewVersion{Key: "skill:" + name, Kind: "skill", Name: name, Tools: locations.Tools, Files: files,
		Origin: catalog.Origin{SourceID: f.src, Path: "/fixture/" + name}})
	if err != nil {
		f.t.Fatal(err)
	}
	return ref
}

func (f *fixture) ok(res api.ActionResult, err error) api.ActionResult {
	f.t.Helper()
	if err != nil {
		f.t.Fatal(err)
	}
	if res.Refused != "" {
		f.t.Fatalf("refused: %s", res.Refused)
	}
	return res
}

func tree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		st, err := envfs.Stat(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		if st.Type == "dir" {
			out[rel] = "dir"
		} else {
			out[rel] = st.Hash
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func sameTree(t *testing.T, label string, want, got map[string]string) {
	t.Helper()
	for p, h := range want {
		if got[p] != h {
			t.Errorf("%s: %s = %q, want %q", label, p, got[p], h)
		}
	}
	for p := range got {
		if _, ok := want[p]; !ok {
			t.Errorf("%s: unexpected %s", label, p)
		}
	}
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=fixture", "-c", "user.email=fixture@example.invalid"}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func repoWithWorktree(t *testing.T) (string, string) {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "example-app")
	os.MkdirAll(repo, 0o755)
	git(t, repo, "init", "-q", "-b", "main")
	git(t, repo, "remote", "add", "origin", "https://github.com/example-org/example-app.git")
	os.WriteFile(filepath.Join(repo, "README.md"), []byte("# example-app\n"), 0o644)
	git(t, repo, "add", "README.md")
	git(t, repo, "commit", "-qm", "init")
	worktree := filepath.Join(t.TempDir(), "example-app-feature")
	git(t, repo, "worktree", "add", "-q", "-b", "feature", worktree)
	return repo, worktree
}

func (f *fixture) project(paths ...string) int64 {
	f.t.Helper()
	var id int64
	for _, p := range paths {
		var err error
		if id, err = f.c.PutWorkspace(catalog.Workspace{Path: p, Remote: "github.com/example-org/example-app", Name: "example-app"}); err != nil {
			f.t.Fatal(err)
		}
	}
	return id
}
