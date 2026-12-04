package environment

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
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

func mustWrite(t *testing.T, path, body string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
}

func mustChmod(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) drift(id int64) []api.DriftFile {
	f.t.Helper()
	d, err := f.env.Drift(id)
	if err != nil {
		f.t.Fatal(err)
	}
	return d
}

func (f *fixture) placement(item, ws int64) catalog.Placement {
	f.t.Helper()
	p, err := f.c.Placement(item, ws)
	if err != nil {
		f.t.Fatal(err)
	}
	return p
}

func activeGlobal(t *testing.T) (*fixture, catalog.Ref, catalog.Placement, string) {
	f := newFixture(t)
	ref := f.skill("release-notes", releaseNotesFiles()...)
	f.ok(f.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID, Tools: []string{"Claude", "Cursor"}}))
	p := f.placement(ref.ItemID, f.global)
	return f, ref, p, filepath.Join(f.homes.Claude, "skills", "release-notes")
}

func TestDriftReportsChangedMissingAndAddedFiles(t *testing.T) {
	f, _, p, root := activeGlobal(t)
	if d := f.drift(p.ID); len(d) != 0 {
		t.Fatalf("fresh projection drifts: %+v", d)
	}
	mustWrite(t, filepath.Join(root, "SKILL.md"), "# edited\n", 0o644)
	mustChmod(t, filepath.Join(root, "scripts", "collect.sh"), 0o644)
	if err := os.Remove(filepath.Join(root, "notes", "private.txt")); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(root, "EXTRA.md"), "new\n", 0o644)
	d, err := f.env.Drift(p.ID)
	want := []string{"EXTRA.md:added", "SKILL.md:changed", "collect.sh:changed", "private.txt:missing"}
	if err != nil || !slices.Equal(statuses(d), want) {
		t.Fatalf("drift %v, %v; want %v", statuses(d), err, want)
	}
}

func TestRevertRemovesAnAddedFolderWithBackup(t *testing.T) {
	f, ref, p, root := activeGlobal(t)
	extra := filepath.Join(root, "my-notes")
	if err := os.Mkdir(extra, 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(extra, "draft.txt"), "keep this\n", 0o644)
	if got := statuses(f.drift(p.ID)); !slices.Equal(got, []string{"my-notes:added"}) {
		t.Fatalf("drift %v", got)
	}
	res := f.ok(f.env.RevertDrift(api.ActionRequest{Action: api.ActionRevertDrift, ItemID: ref.ItemID, WorkspaceID: f.global}))
	if _, err := os.Lstat(extra); !os.IsNotExist(err) {
		t.Fatalf("added folder remains: %v", err)
	}
	backup, err := f.env.Backups.Get(res.Run)
	if err != nil {
		t.Fatal(err)
	}
	backedUp := false
	for _, path := range backup.Paths {
		backedUp = backedUp || path.Path == extra && path.Before.Type == "dir"
	}
	if !backedUp {
		t.Fatalf("no backup for %s: %+v", extra, backup.Paths)
	}
	f.ok(f.env.Deactivate(api.ActionRequest{Action: api.ActionDeactivate, ItemID: ref.ItemID, WorkspaceID: f.global}))
}

func TestAdoptDriftSavesTheEditAsTheNewVersion(t *testing.T) {
	f, ref, p, root := activeGlobal(t)
	mustWrite(t, filepath.Join(root, "SKILL.md"), "# edited on disk\n", 0o644)
	dry := f.ok(f.env.AdoptDrift(api.ActionRequest{Action: api.ActionAdoptDrift, ItemID: ref.ItemID, WorkspaceID: f.global, DryRun: true}))
	if len(dry.Changes) == 0 || dry.Changes[0].Op != "save_version" {
		t.Fatalf("dry run %+v", dry.Changes)
	}
	if versions, err := f.c.Versions(ref.ItemID); err != nil || len(versions) != 1 {
		t.Fatal("dry run saved a version")
	}
	f.ok(f.env.AdoptDrift(api.ActionRequest{Action: api.ActionAdoptDrift, ItemID: ref.ItemID, WorkspaceID: f.global}))
	versions, err := f.c.Versions(ref.ItemID)
	if err != nil {
		t.Fatal(err)
	}
	after := f.placement(ref.ItemID, f.global)
	if len(versions) != 2 || after.VersionID != versions[1].ID || after.ID != p.ID {
		t.Fatalf("versions %+v placement %+v", versions, after)
	}
	if d := f.drift(p.ID); len(d) != 0 {
		t.Fatalf("drift after adopt: %+v", d)
	}
	files, err := f.c.VersionFiles(after.VersionID)
	if err != nil {
		t.Fatal(err)
	}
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
	mustChmod(t, filepath.Join(root, "SKILL.md"), 0o600)
	if d := f.drift(p.ID); len(d) != 0 {
		t.Fatalf("644→600 counted as drift: %+v", d)
	}
	mustChmod(t, filepath.Join(root, "SKILL.md"), 0o755)
	if d := f.drift(p.ID); !slices.Equal(statuses(d), []string{"SKILL.md:changed"}) {
		t.Fatalf("644→755 not drift: %+v", d)
	}
}

func TestRevertDriftRewritesTheCatalogVersion(t *testing.T) {
	f, ref, p, root := activeGlobal(t)
	clean := tree(t, f.home)
	mustWrite(t, filepath.Join(root, "SKILL.md"), "# edited\n", 0o600)
	mustWrite(t, filepath.Join(root, "EXTRA.md"), "new\n", 0o644)
	res := f.ok(f.env.RevertDrift(api.ActionRequest{Action: api.ActionRevertDrift, ItemID: ref.ItemID, WorkspaceID: f.global}))
	sameTree(t, "after revert", clean, tree(t, f.home))
	if d := f.drift(p.ID); len(d) != 0 {
		t.Fatalf("drift after revert: %+v", d)
	}
	if _, err := f.env.Backups.Restore(res.Run); err != nil {
		t.Fatal(err)
	}
	if body, err := os.ReadFile(filepath.Join(root, "EXTRA.md")); err != nil || string(body) != "new\n" {
		t.Fatalf("restore did not bring back the added file: %q", body)
	}
}

func TestChooseVersionRewritesAnActivePlacement(t *testing.T) {
	f, ref, _, root := activeGlobal(t)
	v2, err := f.c.PutVersion(catalog.NewVersion{Key: "skill:release-notes", Kind: "skill", Name: "release-notes",
		Files: []catalog.File{{Path: "SKILL.md", Mode: 0o644, Content: []byte("# Release notes v2\n")}}, Origin: catalog.Origin{SourceID: f.src, Path: "/v2"}})
	if err != nil {
		t.Fatal(err)
	}
	f.ok(f.env.ChooseVersion(api.ActionRequest{Action: api.ActionChooseVersion, ItemID: ref.ItemID, WorkspaceID: f.global, VersionID: v2.VersionID}))
	if body, err := os.ReadFile(filepath.Join(root, "SKILL.md")); err != nil || string(body) != "# Release notes v2\n" {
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
	p := f.placement(ref.ItemID, ws)
	d := f.drift(p.ID)
	if len(d) != 1 || d[0].Status != "missing" || d[0].Path != filepath.Join(worktree, ".claude", "skills", "release-notes") {
		t.Fatalf("drift %+v", d)
	}
	f.ok(f.env.RevertDrift(api.ActionRequest{Action: api.ActionRevertDrift, ItemID: ref.ItemID, WorkspaceID: ws}))
	if _, err := os.Stat(filepath.Join(worktree, ".claude", "skills", "release-notes", "SKILL.md")); err != nil {
		t.Fatal(err)
	}
}

func TestDriftIgnoresFilesTheScannerSkips(t *testing.T) {
	f, _, p, root := activeGlobal(t)
	mustWrite(t, filepath.Join(root, ".DS_Store"), "x", 0o644)
	if err := os.MkdirAll(filepath.Join(root, "__pycache__"), 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(root, "__pycache__", "x.pyc"), "x", 0o644)
	if d := f.drift(p.ID); len(d) != 0 {
		t.Fatalf("skipped names count as drift: %+v", d)
	}
}

func TestAdoptRefusalsAreResultsNotErrors(t *testing.T) {
	f, ref, p, root := activeGlobal(t)
	req := api.ActionRequest{Action: api.ActionAdoptDrift, ItemID: ref.ItemID, WorkspaceID: f.global, DryRun: true}
	refused := func(want string) {
		t.Helper()
		res, err := f.env.AdoptDrift(req)
		if err != nil || !strings.Contains(res.Refused, want) || len(res.Changes) != 0 {
			t.Fatalf("res %+v, err %v; want refusal containing %q", res, err, want)
		}
	}
	refused("no drift to adopt")

	mustWrite(t, filepath.Join(root, "SKILL.md"), "# edited\n", 0o644)
	before := tree(t, f.home)
	if err := os.Remove(filepath.Join(root, "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	refused("SKILL.md is gone")
	mustWrite(t, filepath.Join(root, "SKILL.md"), "# edited\n", 0o644)
	sameTree(t, "after refusals", before, tree(t, f.home))

	g := newFixture(t)
	gref := g.skill("lint-rules", releaseNotesFiles()...)
	g.ok(g.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: gref.ItemID, Tools: []string{"Claude", "Codex"}}))
	mustWrite(t, filepath.Join(g.homes.Claude, "skills", "lint-rules", "SKILL.md"), "# one\n", 0o644)
	mustWrite(t, filepath.Join(g.homes.Agents, "skills", "lint-rules", "SKILL.md"), "# two\n", 0o644)
	req = api.ActionRequest{Action: api.ActionAdoptDrift, ItemID: gref.ItemID, WorkspaceID: g.global, DryRun: true}
	f = g
	refused("pick the copy to adopt")
	req.Path = filepath.Join(g.home, "nowhere")
	refused("pick the copy to adopt")
	ref, p = gref, g.placement(gref.ItemID, g.global)
	if got := f.placement(ref.ItemID, f.global); got.VersionID != p.VersionID {
		t.Fatal("refusal changed the placement")
	}
}
