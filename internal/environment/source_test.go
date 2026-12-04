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

func TestSetSourceRules(t *testing.T) {
	f, ref, _, root := activeGlobal(t)
	dir := filepath.Join(f.home, "edit", "release-notes")
	req := func(path string, dry bool) api.ActionRequest {
		return api.ActionRequest{Action: api.ActionSetSource, ItemID: ref.ItemID, Path: path, DryRun: dry}
	}
	if res, err := f.env.SetSource(req(dir, true)); err != nil || res.Refused != dir+" has no SKILL.md" {
		t.Fatalf("missing folder: %+v %v", res, err)
	}
	if _, err := f.env.SetSource(req("relative/path", true)); err == nil {
		t.Fatal("relative path accepted")
	}
	if res, _ := f.env.SetSource(req(root, true)); res.Refused != root+" is a projected copy; point at the folder you edit" {
		t.Fatalf("projected root: %+v", res)
	}
	writeSkillDir(t, dir, releaseNotesFiles()[:2])
	dry := f.ok(f.env.SetSource(req(dir, true)))
	if len(dry.Changes) != 1 || dry.Changes[0].Op != "set_source" {
		t.Fatalf("dry changes %+v", dry.Changes)
	}
	if got, _ := f.c.ItemSource(ref.ItemID); got != "" {
		t.Fatal("dry run saved the edit location")
	}
	f.ok(f.env.SetSource(req(dir, false)))
	if got, _ := f.c.ItemSource(ref.ItemID); got != dir {
		t.Fatalf("source = %q", got)
	}
	f.ok(f.env.SetSource(req("", false)))
	if got, _ := f.c.ItemSource(ref.ItemID); got != "" {
		t.Fatalf("cleared source = %q", got)
	}
}

func TestChooseVersionPinsAndFollowSourceUnpins(t *testing.T) {
	f, ref, p, _ := activeGlobal(t)
	v2 := f.skill("release-notes", plainSkill("# v2\n")...)
	f.ok(f.env.ChooseVersion(api.ActionRequest{Action: api.ActionChooseVersion, ItemID: ref.ItemID, WorkspaceID: f.global, VersionID: v2.VersionID}))
	if f.placement(ref.ItemID, f.global).Follow {
		t.Fatal("choose_version left the placement following")
	}
	before, err := f.c.Projections(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	f.ok(f.env.FollowSource(api.ActionRequest{Action: api.ActionFollowSource, ItemID: ref.ItemID, WorkspaceID: f.global}))
	after := f.placement(ref.ItemID, f.global)
	if !after.Follow || after.VersionID != v2.VersionID {
		t.Fatalf("follow_source: %+v", after)
	}
	rows, err := f.c.Projections(p.ID)
	if err != nil || len(rows) != len(before) {
		t.Fatalf("follow_source dropped projections: %d → %d %v", len(before), len(rows), err)
	}
	if res, _ := f.env.FollowSource(api.ActionRequest{Action: api.ActionFollowSource, ItemID: ref.ItemID, WorkspaceID: f.global}); res.Refused != "already follows its edit location" {
		t.Fatalf("second follow: %+v", res)
	}
}

func TestSetSourceRefusesOtherKinds(t *testing.T) {
	f := newFixture(t)
	ref, err := f.c.PutVersion(catalog.NewVersion{Key: "rule:AGENTS.md", Kind: "rule", Name: "AGENTS.md", Tools: []string{"Codex"},
		Files: []catalog.File{{Path: "AGENTS.md", Mode: 0o644, Content: []byte("# rules\n")}}, Origin: catalog.Origin{SourceID: f.src, Path: "/fixture/AGENTS.md"}})
	if err != nil {
		t.Fatal(err)
	}
	res, err := f.env.SetSource(api.ActionRequest{Action: api.ActionSetSource, ItemID: ref.ItemID, Path: "/fixture/rules", DryRun: true})
	if err != nil || res.Refused != "edit locations for rule items come in a later phase" {
		t.Fatalf("rule source: %+v %v", res, err)
	}
}

func sourcedGlobal(t *testing.T) (*fixture, catalog.Ref, catalog.Placement, string, string) {
	f, ref, p, root := activeGlobal(t)
	dir := filepath.Join(f.home, "edit", "release-notes")
	writeSkillDir(t, dir, releaseNotesFiles())
	if err := f.c.SetItemSource(ref.ItemID, dir); err != nil {
		t.Fatal(err)
	}
	return f, ref, p, root, dir
}

func TestUpdateFromSourceWritesTheEditedVersion(t *testing.T) {
	f, ref, p, root, dir := sourcedGlobal(t)
	upd := api.ActionRequest{Action: api.ActionUpdateFromSource, ItemID: ref.ItemID, WorkspaceID: f.global}
	if res, _ := f.env.UpdateFromSource(upd); res.Refused != "already matches its edit location" {
		t.Fatalf("unchanged source: %+v", res)
	}
	mustWrite(t, filepath.Join(dir, "SKILL.md"), "# edited in the repo\n", 0o644)
	dryReq := upd
	dryReq.DryRun = true
	dry := f.ok(f.env.UpdateFromSource(dryReq))
	if dry.Changes[0].Op != "save_version" {
		t.Fatalf("dry %+v", dry.Changes)
	}
	if v, _ := f.c.Versions(ref.ItemID); len(v) != 1 {
		t.Fatal("dry run saved a version")
	}
	res := f.ok(f.env.UpdateFromSource(upd))
	if res.Run == "" {
		t.Fatal("no backup run")
	}
	got, err := os.ReadFile(filepath.Join(root, "SKILL.md"))
	if err != nil || string(got) != "# edited in the repo\n" {
		t.Fatalf("projected SKILL.md %q %v", got, err)
	}
	after := f.placement(ref.ItemID, f.global)
	versions, _ := f.c.Versions(ref.ItemID)
	if len(versions) != 2 || after.VersionID != versions[1].ID || after.ID != p.ID || !after.Follow {
		t.Fatalf("versions %+v placement %+v", versions, after)
	}
	if d := f.drift(p.ID); len(d) != 0 {
		t.Fatalf("drift after update: %+v", d)
	}
}

func TestUpdateFromSourceRefusesDriftOnDisk(t *testing.T) {
	f, ref, _, root, dir := sourcedGlobal(t)
	mustWrite(t, filepath.Join(dir, "SKILL.md"), "# edited in the repo\n", 0o644)
	mustWrite(t, filepath.Join(root, "SKILL.md"), "# edited in the tool folder\n", 0o644)
	res, err := f.env.UpdateFromSource(api.ActionRequest{Action: api.ActionUpdateFromSource, ItemID: ref.ItemID, WorkspaceID: f.global})
	if err != nil || res.Refused == "" {
		t.Fatalf("drift not refused: %+v %v", res, err)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "SKILL.md")); string(got) != "# edited in the tool folder\n" {
		t.Fatal("refused update overwrote the tool folder")
	}
}

func TestUpdateFromSourceOnInactivePlacementWritesNothing(t *testing.T) {
	f, ref, _, root, dir := sourcedGlobal(t)
	f.ok(f.env.Deactivate(api.ActionRequest{Action: api.ActionDeactivate, ItemID: ref.ItemID, WorkspaceID: f.global}))
	mustWrite(t, filepath.Join(dir, "SKILL.md"), "# edited in the repo\n", 0o644)
	f.ok(f.env.UpdateFromSource(api.ActionRequest{Action: api.ActionUpdateFromSource, ItemID: ref.ItemID, WorkspaceID: f.global}))
	if _, err := os.Lstat(root); err == nil {
		t.Fatal("inactive update wrote the tool folder")
	}
	versions, _ := f.c.Versions(ref.ItemID)
	if p := f.placement(ref.ItemID, f.global); len(versions) != 2 || p.VersionID != versions[1].ID || p.State != "inactive" {
		t.Fatalf("inactive placement %+v versions %+v", p, versions)
	}
}

func TestUpdateFromSourceRestoresThroughTheBackupRun(t *testing.T) {
	f, ref, _, root, dir := sourcedGlobal(t)
	before := tree(t, root)
	mustWrite(t, filepath.Join(dir, "SKILL.md"), "# edited in the repo\n", 0o644)
	res := f.ok(f.env.UpdateFromSource(api.ActionRequest{Action: api.ActionUpdateFromSource, ItemID: ref.ItemID, WorkspaceID: f.global}))
	f.ok(f.env.Restore(api.ActionRequest{Action: api.ActionRestoreBackup, Run: res.Run}))
	sameTree(t, "after restore", before, tree(t, root))
}
