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
	if !f.placement(ref.ItemID, f.global).Pinned {
		t.Fatal("choose_version left the placement following")
	}
	before, err := f.c.Projections(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	f.ok(f.env.FollowSource(api.ActionRequest{Action: api.ActionFollowSource, ItemID: ref.ItemID, WorkspaceID: f.global}))
	after := f.placement(ref.ItemID, f.global)
	if after.Pinned || after.VersionID != v2.VersionID {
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
	ref, err := f.c.PutVersion(catalog.NewVersion{Key: "memory:note.md", Kind: "memory", Name: "note.md", Tools: []string{"Claude"},
		Files: []catalog.File{{Path: "note.md", Mode: 0o644, Content: []byte("# note\n")}}, Origin: catalog.Origin{SourceID: f.src, Path: "/fixture/note.md"}})
	if err != nil {
		t.Fatal(err)
	}
	res, err := f.env.SetSource(api.ActionRequest{Action: api.ActionSetSource, ItemID: ref.ItemID, Path: "/fixture/note.md", DryRun: true})
	if err != nil || res.Refused != "edit locations for memory items come in a later phase" {
		t.Fatalf("memory source: %+v %v", res, err)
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
	if len(versions) != 2 || after.VersionID != versions[1].ID || after.ID != p.ID || after.Pinned {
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

func TestCatalogItemsReportSourceAndPlacements(t *testing.T) {
	f, ref, _, _, dir := sourcedGlobal(t)
	mustWrite(t, filepath.Join(dir, "SKILL.md"), "# edited in the repo\n", 0o644)
	items, err := f.env.CatalogItems(catalog.ItemFilter{})
	if err != nil {
		t.Fatal(err)
	}
	var got api.CatalogItem
	for _, it := range items {
		if it.ID == ref.ItemID {
			got = it
		}
	}
	if got.Source != dir || got.SourceState != "newer" || len(got.Placements) != 1 || !got.Placements[0].Behind || !got.Placements[0].Follow {
		t.Fatalf("catalog item %+v", got)
	}
	detail, err := f.env.Item(ref.ItemID)
	if err != nil || detail.Source != dir || !detail.Placements[0].Behind {
		t.Fatalf("detail %+v %v", detail, err)
	}
}

func TestUpdateSourcesSkipsPinnedPlacements(t *testing.T) {
	f, _, _, root, dir := sourcedGlobal(t)
	other := f.skill("changelog", plainSkill("# changelog v1\n")...)
	f.ok(f.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: other.ItemID, Tools: []string{"Claude"}}))
	otherDir := filepath.Join(f.home, "edit", "changelog")
	writeSkillDir(t, otherDir, plainSkill("# changelog v2\n"))
	if err := f.c.SetItemSource(other.ItemID, otherDir); err != nil {
		t.Fatal(err)
	}
	pinned := f.placement(other.ItemID, f.global)
	pinned.Pinned = true
	rows, _ := f.c.Projections(pinned.ID)
	if _, err := f.c.SavePlacement(catalog.PlacementChange{Placement: pinned, Projections: rows}); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(dir, "SKILL.md"), "# edited in the repo\n", 0o644)
	dry, err := f.env.UpdateSources(true)
	if err != nil || len(dry) != 1 || dry[0].Item != "release-notes" {
		t.Fatalf("dry updates %+v %v", dry, err)
	}
	if _, err := f.env.UpdateSources(false); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "SKILL.md")); string(got) != "# edited in the repo\n" {
		t.Fatalf("followed placement not updated: %q", got)
	}
	if got, _ := os.ReadFile(filepath.Join(f.homes.Claude, "skills", "changelog", "SKILL.md")); string(got) != "# changelog v1\n" {
		t.Fatalf("pinned placement updated: %q", got)
	}
}

func TestUnreadableEditLocationIsReportedPerItem(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads folders without permission")
	}
	f, ref, _, _, dir := sourcedGlobal(t)
	locked := filepath.Join(dir, "locked")
	if err := os.Mkdir(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(locked, 0o755) })
	items, err := f.env.CatalogItems(catalog.ItemFilter{})
	if err != nil {
		t.Fatal(err)
	}
	var got api.CatalogItem
	for _, it := range items {
		if it.ID == ref.ItemID {
			got = it
		}
	}
	if got.SourceState != "unreadable" || !strings.Contains(got.SourceError, "permission denied") || got.Placements[0].Behind {
		t.Fatalf("catalog item %+v", got)
	}
	detail, err := f.env.Item(ref.ItemID)
	if err != nil || detail.SourceState != "unreadable" || !strings.Contains(detail.SourceError, "permission denied") {
		t.Fatalf("detail %+v %v", detail, err)
	}
	res, err := f.env.UpdateFromSource(api.ActionRequest{Action: api.ActionUpdateFromSource, ItemID: ref.ItemID, WorkspaceID: f.global})
	if err != nil || !strings.Contains(res.Refused, "permission denied") {
		t.Fatalf("update %+v %v", res, err)
	}
	bulk, err := f.env.UpdateSources(true)
	if err != nil || len(bulk) != 1 || !strings.Contains(bulk[0].Result.Refused, "permission denied") {
		t.Fatalf("update-sources %+v %v", bulk, err)
	}
}

func TestSymlinkedEditLocationReadsThroughTheLink(t *testing.T) {
	f, ref, _, _, dir := sourcedGlobal(t)
	link := filepath.Join(f.home, "edit", "release-notes-link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	f.ok(f.env.SetSource(api.ActionRequest{Action: api.ActionSetSource, ItemID: ref.ItemID, Path: link}))
	if got, _ := f.c.ItemSource(ref.ItemID); got != link {
		t.Fatalf("stored source %q, want the link the user gave", got)
	}
	item, _ := f.c.ItemInfo(ref.ItemID)
	if s, err := f.env.sourceStatus(item); err != nil || s.State != "same" || s.Path != link {
		t.Fatalf("unchanged through link: %+v %v", s, err)
	}
	mustWrite(t, filepath.Join(dir, "SKILL.md"), "# edited in the repo\n", 0o644)
	if s, err := f.env.sourceStatus(item); err != nil || s.State != "newer" {
		t.Fatalf("edited through link: %+v %v", s, err)
	}
}

func TestSetSourceRefusesALinkToAProjectedCopy(t *testing.T) {
	f, ref, _, root := activeGlobal(t)
	link := filepath.Join(f.home, "edit", "projected-link")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	res, err := f.env.SetSource(api.ActionRequest{Action: api.ActionSetSource, ItemID: ref.ItemID, Path: link, DryRun: true})
	if err != nil || !strings.HasSuffix(res.Refused, "is a projected copy; point at the folder you edit") {
		t.Fatalf("link to projected root: %+v %v", res, err)
	}
}

func TestSourceMatchingAnEarlierVersionIsOlder(t *testing.T) {
	f, ref, _, _, dir := sourcedGlobal(t)
	original := string(releaseNotesFiles()[0].Content)
	mustWrite(t, filepath.Join(dir, "SKILL.md"), "# edited in the repo\n", 0o644)
	upd := api.ActionRequest{Action: api.ActionUpdateFromSource, ItemID: ref.ItemID, WorkspaceID: f.global}
	f.ok(f.env.UpdateFromSource(upd))
	mustWrite(t, filepath.Join(dir, "SKILL.md"), original, 0o644)
	item, _ := f.c.ItemInfo(ref.ItemID)
	src, err := f.env.sourceStatus(item)
	if err != nil || src.State != "older" || src.VersionID != ref.VersionID {
		t.Fatalf("source back on v1: %+v %v", src, err)
	}
	if !behind(src, f.placement(ref.ItemID, f.global)) {
		t.Fatal("placement on v2 not behind a source on v1")
	}
	dry := upd
	dry.DryRun = true
	res := f.ok(f.env.UpdateFromSource(dry))
	if !slices.Contains(res.Warnings, "moves release-notes in Global back to an earlier version") {
		t.Fatalf("warnings %+v", res.Warnings)
	}
	bulk, err := f.env.UpdateSources(false)
	if err != nil || len(bulk) != 1 || bulk[0].Result.Refused != "edit location matches an earlier version; update this one by hand" {
		t.Fatalf("update-sources %+v %v", bulk, err)
	}
	if p := f.placement(ref.ItemID, f.global); p.VersionID == ref.VersionID {
		t.Fatal("update-sources moved the placement back")
	}
}

func TestUpdateFromSourceOnInactivePlacementListsTheVersionSwitch(t *testing.T) {
	f, ref, _, _, dir := sourcedGlobal(t)
	original := string(releaseNotesFiles()[0].Content)
	mustWrite(t, filepath.Join(dir, "SKILL.md"), "# edited in the repo\n", 0o644)
	upd := api.ActionRequest{Action: api.ActionUpdateFromSource, ItemID: ref.ItemID, WorkspaceID: f.global}
	f.ok(f.env.UpdateFromSource(upd))
	f.ok(f.env.Deactivate(api.ActionRequest{Action: api.ActionDeactivate, ItemID: ref.ItemID, WorkspaceID: f.global}))
	mustWrite(t, filepath.Join(dir, "SKILL.md"), original, 0o644)
	var digest string
	versions, _ := f.c.Versions(ref.ItemID)
	for _, v := range versions {
		if v.ID == ref.VersionID {
			digest = v.Digest
		}
	}
	dry := upd
	dry.DryRun = true
	res := f.ok(f.env.UpdateFromSource(dry))
	want := api.Change{Op: "use_version", Detail: "use version " + digest[:8] + " of release-notes in Global"}
	if len(res.Changes) != 1 || res.Changes[0] != want || len(res.Backups) != 0 {
		t.Fatalf("changes %+v backups %+v", res.Changes, res.Backups)
	}
	f.ok(f.env.UpdateFromSource(upd))
	if p := f.placement(ref.ItemID, f.global); p.VersionID != ref.VersionID || p.State != "inactive" {
		t.Fatalf("placement %+v", p)
	}
}

func TestSetSourceAcceptsAHookScriptThroughALinkedFolder(t *testing.T) {
	h := newHookHome(t)
	ref := h.hookItem("fmt-guard.sh", hookBody("fmt-guard.sh"))
	path := h.script("fmt-guard.sh", hookBody("fmt-guard.sh"))
	h.setSource(ref.ItemID, path)
	if got, _ := h.c.ItemSource(ref.ItemID); got != path {
		t.Fatalf("source = %q, want the linked path as given", got)
	}
	item, _ := h.c.ItemInfo(ref.ItemID)
	s, err := h.env.sourceStatus(item)
	if err != nil || s.State != "same" || s.VersionID != ref.VersionID {
		t.Fatalf("status %+v %v", s, err)
	}
	mustWrite(t, filepath.Join(h.repo, "hooks", "fmt-guard.sh"), "#!/bin/sh\nexit 1\n", 0o755)
	s, _ = h.env.sourceStatus(item)
	if s.State != "newer" || len(s.Files) != 1 || s.Files[0].Path != "fmt-guard.sh" || s.Files[0].Mode != 0o755 {
		t.Fatalf("edited script: %+v", s)
	}
	if err := os.Remove(filepath.Join(h.repo, "hooks", "fmt-guard.sh")); err != nil {
		t.Fatal(err)
	}
	if s, _ = h.env.sourceStatus(item); s.State != "missing" {
		t.Fatalf("removed script: %+v", s)
	}
}

func TestSetSourceRefusesAHookFolderOrMissingScript(t *testing.T) {
	h := newHookHome(t)
	ref := h.hookItem("fmt-guard.sh", hookBody("fmt-guard.sh"))
	set := func(path string) string {
		res, err := h.env.SetSource(api.ActionRequest{Action: api.ActionSetSource, ItemID: ref.ItemID, Path: path, DryRun: true})
		if err != nil {
			t.Fatal(err)
		}
		return res.Refused
	}
	if got := set(h.scripts); got != h.scripts+" is not a hook script" {
		t.Fatalf("folder: %q", got)
	}
	missing := filepath.Join(h.scripts, "absent.sh")
	if got := set(missing); got != missing+" is missing" {
		t.Fatalf("missing: %q", got)
	}
	readme := filepath.Join(h.repo, "hooks", "README.md")
	mustWrite(t, readme, "# hooks\n", 0o644)
	if got := set(readme); got != readme+" is not a hook script" {
		t.Fatalf("readme: %q", got)
	}
}

func TestSetSourceRefusesAProjectedCopyUnderALinkedHome(t *testing.T) {
	f := newFixture(t)
	real := filepath.Join(t.TempDir(), "claude-real")
	if err := os.MkdirAll(filepath.Join(real, "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(f.homes.Claude); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, f.homes.Claude); err != nil {
		t.Fatal(err)
	}
	ref := f.skill("release-notes", releaseNotesFiles()...)
	f.ok(f.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID, Tools: []string{"Claude", "Cursor"}}))
	copyPath := filepath.Join(real, "skills", "release-notes")
	res, err := f.env.SetSource(api.ActionRequest{Action: api.ActionSetSource, ItemID: ref.ItemID, Path: copyPath, DryRun: true})
	if err != nil || res.Refused != copyPath+" is a projected copy; point at the folder you edit" {
		t.Fatalf("real path of a projected copy: %+v %v", res, err)
	}
}

func TestUnderProjectionTreatsUnderscoresLiterally(t *testing.T) {
	f := newFixture(t)
	ref := f.skill("a_b", plainSkill("# a_b\n")...)
	f.ok(f.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID, Tools: []string{"Claude", "Cursor"}}))
	other := filepath.Join(f.homes.Claude, "skills", "aXb", "nested")
	projected, err := f.env.underProjection(other)
	if err != nil || projected {
		t.Fatalf("%s read as under a_b: %v %v", other, projected, err)
	}
}
