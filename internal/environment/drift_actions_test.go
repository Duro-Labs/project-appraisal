package environment

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"appraisal/internal/api"
	"appraisal/internal/catalog"
)

func statuses(d []api.DriftFile) []string {
	var out []string
	for _, f := range d {
		out = append(out, filepath.Base(f.Path)+":"+f.Status)
	}
	slices.Sort(out)
	return out
}

func activeGlobal(t *testing.T) (*fixture, catalog.Ref, catalog.Placement, string) {
	f := newFixture(t)
	ref := f.skill("release-notes", releaseNotesFiles()...)
	f.ok(f.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID, Tools: []string{"Claude", "Cursor"}}))
	p, _ := f.c.Placement(ref.ItemID, f.global)
	return f, ref, p, filepath.Join(f.homes.Claude, "skills", "release-notes")
}

func TestDriftReportsChangedMissingAndAddedFiles(t *testing.T) {
	f, _, p, root := activeGlobal(t)
	if d, _ := f.env.Drift(p.ID); len(d) != 0 {
		t.Fatalf("fresh projection drifts: %+v", d)
	}
	os.WriteFile(filepath.Join(root, "SKILL.md"), []byte("# edited\n"), 0o644)
	os.Chmod(filepath.Join(root, "scripts", "collect.sh"), 0o644)
	os.Remove(filepath.Join(root, "notes", "private.txt"))
	os.WriteFile(filepath.Join(root, "EXTRA.md"), []byte("new\n"), 0o644)
	d, err := f.env.Drift(p.ID)
	want := []string{"EXTRA.md:added", "SKILL.md:changed", "collect.sh:changed", "private.txt:missing"}
	if err != nil || !slices.Equal(statuses(d), want) {
		t.Fatalf("drift %v, %v; want %v", statuses(d), err, want)
	}
}

func TestAdoptDriftSavesTheEditAsTheNewVersion(t *testing.T) {
	f, ref, p, root := activeGlobal(t)
	os.WriteFile(filepath.Join(root, "SKILL.md"), []byte("# edited on disk\n"), 0o644)
	dry := f.ok(f.env.AdoptDrift(api.ActionRequest{Action: api.ActionAdoptDrift, ItemID: ref.ItemID, WorkspaceID: f.global, DryRun: true}))
	if len(dry.Changes) == 0 || dry.Changes[0].Op != "save_version" {
		t.Fatalf("dry run %+v", dry.Changes)
	}
	if versions, _ := f.c.Versions(ref.ItemID); len(versions) != 1 {
		t.Fatal("dry run saved a version")
	}
	f.ok(f.env.AdoptDrift(api.ActionRequest{Action: api.ActionAdoptDrift, ItemID: ref.ItemID, WorkspaceID: f.global}))
	versions, _ := f.c.Versions(ref.ItemID)
	after, _ := f.c.Placement(ref.ItemID, f.global)
	if len(versions) != 2 || after.VersionID != versions[1].ID || after.ID != p.ID {
		t.Fatalf("versions %+v placement %+v", versions, after)
	}
	if d, _ := f.env.Drift(p.ID); len(d) != 0 {
		t.Fatalf("drift after adopt: %+v", d)
	}
	files, _ := f.c.VersionFiles(after.VersionID)
	paths := map[string]catalog.File{}
	for _, file := range files {
		paths[file.Path] = file
	}
	if string(paths["SKILL.md"].Content) != "# edited on disk\n" {
		t.Fatalf("adopted content %q", paths["SKILL.md"].Content)
	}
	if ref := paths["REFERENCE.md"]; ref.Link != "../shared/REFERENCE.md" || string(ref.Content) != "# Shared reference\n" {
		t.Fatalf("dangling link lost or changed by adoption: %+v", ref)
	}
	if _, err := os.Lstat(filepath.Join(root, "REFERENCE.md")); err != nil {
		t.Fatal("adoption removed the link from disk")
	}
}

func TestModeClassDecidesModeDrift(t *testing.T) {
	f, _, p, root := activeGlobal(t)
	os.Chmod(filepath.Join(root, "SKILL.md"), 0o600)
	if d, _ := f.env.Drift(p.ID); len(d) != 0 {
		t.Fatalf("644→600 counted as drift: %+v", d)
	}
	os.Chmod(filepath.Join(root, "SKILL.md"), 0o755)
	if d, _ := f.env.Drift(p.ID); !slices.Equal(statuses(d), []string{"SKILL.md:changed"}) {
		t.Fatalf("644→755 not drift: %+v", d)
	}
}

func TestRevertDriftRewritesTheCatalogVersion(t *testing.T) {
	f, ref, p, root := activeGlobal(t)
	clean := tree(t, f.home)
	os.WriteFile(filepath.Join(root, "SKILL.md"), []byte("# edited\n"), 0o600)
	os.WriteFile(filepath.Join(root, "EXTRA.md"), []byte("new\n"), 0o644)
	res := f.ok(f.env.RevertDrift(api.ActionRequest{Action: api.ActionRevertDrift, ItemID: ref.ItemID, WorkspaceID: f.global}))
	sameTree(t, "after revert", clean, tree(t, f.home))
	if d, _ := f.env.Drift(p.ID); len(d) != 0 {
		t.Fatalf("drift after revert: %+v", d)
	}
	if _, err := f.env.Backups.Restore(res.Run); err != nil {
		t.Fatal(err)
	}
	if body, _ := os.ReadFile(filepath.Join(root, "EXTRA.md")); string(body) != "new\n" {
		t.Fatalf("restore did not bring back the added file: %q", body)
	}
}

func TestChooseVersionRewritesAnActivePlacement(t *testing.T) {
	f, ref, _, root := activeGlobal(t)
	v2, _ := f.c.PutVersion(catalog.NewVersion{Key: "skill:release-notes", Kind: "skill", Name: "release-notes",
		Files: []catalog.File{{Path: "SKILL.md", Mode: 0o644, Content: []byte("# Release notes v2\n")}}, Origin: catalog.Origin{SourceID: f.src, Path: "/v2"}})
	f.ok(f.env.ChooseVersion(api.ActionRequest{Action: api.ActionChooseVersion, ItemID: ref.ItemID, WorkspaceID: f.global, VersionID: v2.VersionID}))
	if body, _ := os.ReadFile(filepath.Join(root, "SKILL.md")); string(body) != "# Release notes v2\n" {
		t.Fatalf("SKILL.md %q", body)
	}
	if _, err := os.Stat(filepath.Join(root, "scripts")); !os.IsNotExist(err) {
		t.Fatal("files of the old version left behind")
	}
	f.ok(f.env.ChooseVersion(api.ActionRequest{Action: api.ActionChooseVersion, ItemID: ref.ItemID, WorkspaceID: f.global, VersionID: ref.VersionID}))
	if _, err := os.Stat(filepath.Join(root, "scripts", "collect.sh")); err != nil {
		t.Fatal("switching back did not rewrite the first version")
	}
}

func TestNewWorktreeShowsAsMissingAndRevertWritesIt(t *testing.T) {
	f := newFixture(t)
	repo, worktree := repoWithWorktree(t)
	ws := f.project(repo)
	ref := f.skill("release-notes", releaseNotesFiles()...)
	f.ok(f.env.Activate(api.ActionRequest{Action: api.ActionAddToProject, ItemID: ref.ItemID, WorkspaceID: ws, Tools: []string{"Claude"}}))
	f.project(worktree)
	p, _ := f.c.Placement(ref.ItemID, ws)
	d, _ := f.env.Drift(p.ID)
	if len(d) != 1 || d[0].Status != "missing" || d[0].Path != filepath.Join(worktree, ".claude", "skills", "release-notes") {
		t.Fatalf("drift %+v", d)
	}
	f.ok(f.env.RevertDrift(api.ActionRequest{Action: api.ActionRevertDrift, ItemID: ref.ItemID, WorkspaceID: ws}))
	if _, err := os.Stat(filepath.Join(worktree, ".claude", "skills", "release-notes", "SKILL.md")); err != nil {
		t.Fatal(err)
	}
}
