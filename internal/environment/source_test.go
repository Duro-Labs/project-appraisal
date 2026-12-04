package environment

import (
	"os"
	"path/filepath"
	"testing"

	"appraisal/internal/api"
	"appraisal/internal/catalog"
)

func writeSkillDir(t *testing.T, dir string, files []catalog.File) {
	t.Helper()
	for _, f := range files {
		p := filepath.Join(dir, filepath.FromSlash(f.Path))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if f.Link != "" {
			if err := os.Symlink(f.Link, p); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.WriteFile(p, f.Content, os.FileMode(f.Mode)); err != nil {
			t.Fatal(err)
		}
	}
}

func plainSkill(body string) []catalog.File {
	return []catalog.File{
		{Path: "SKILL.md", Mode: 0o644, Content: []byte(body)},
		{Path: "scripts/run.sh", Mode: 0o755, Content: []byte("#!/bin/sh\necho hi\n")},
	}
}

func TestSourceStatusStates(t *testing.T) {
	f := newFixture(t)
	ref := f.skill("release-notes", plainSkill("# v1\n")...)
	item, err := f.c.ItemInfo(ref.ItemID)
	if err != nil {
		t.Fatal(err)
	}
	if s, err := f.env.sourceStatus(item); err != nil || s.State != "" {
		t.Fatalf("no source: %+v %v", s, err)
	}
	dir := filepath.Join(f.home, "edit", "release-notes")
	if err := f.c.SetItemSource(ref.ItemID, dir); err != nil {
		t.Fatal(err)
	}
	if s, _ := f.env.sourceStatus(item); s.State != "missing" {
		t.Fatalf("absent folder: %+v", s)
	}
	writeSkillDir(t, dir, plainSkill("# v1\n"))
	s, err := f.env.sourceStatus(item)
	if err != nil || s.State != "same" || s.VersionID != ref.VersionID {
		t.Fatalf("same content: %+v %v", s, err)
	}
	mustWrite(t, filepath.Join(dir, "SKILL.md"), "# v2\n", 0o644)
	s, err = f.env.sourceStatus(item)
	if err != nil || s.State != "newer" || s.VersionID != 0 || len(s.Files) != 2 {
		t.Fatalf("edited content: %+v %v", s, err)
	}
	if !behind(s, catalog.Placement{VersionID: ref.VersionID}) {
		t.Fatal("placement on v1 not behind an edited source")
	}
	if err := os.Remove(filepath.Join(dir, "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	if s, _ := f.env.sourceStatus(item); s.State != "missing" {
		t.Fatalf("no SKILL.md: %+v", s)
	}
	_ = api.ActionSetSource
}
