package backup

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"appraisal/internal/catalog"
	"appraisal/internal/envfs"
	"appraisal/internal/store"
)

func newStore(t *testing.T) Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "appraisal.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	c, err := catalog.Open(st.DB())
	if err != nil {
		t.Fatal(err)
	}
	return Store{Root: filepath.Join(t.TempDir(), "backups"), Catalog: c}
}

func hashes(t *testing.T, paths ...string) []string {
	var out []string
	for _, p := range paths {
		st, err := envfs.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, st.Hash)
	}
	return out
}

func TestRestorePutsFilesLinksFoldersAndAbsentPathsBack(t *testing.T) {
	s := newStore(t)
	home := t.TempDir()
	file := filepath.Join(home, "file.sh")
	folder := filepath.Join(home, "skill")
	link := filepath.Join(home, "link")
	absent := filepath.Join(home, "new")
	os.WriteFile(file, []byte("one\n"), 0o755)
	os.MkdirAll(filepath.Join(folder, "scripts"), 0o755)
	os.WriteFile(filepath.Join(folder, "scripts", "a.sh"), []byte("a\n"), 0o700)
	os.Symlink("../target", link)
	before := hashes(t, file, folder, link, absent)

	run, err := s.Begin("make_global", map[string]string{"why": "test"}, catalog.Snapshot{})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{file, folder, link, absent, file} {
		if err := run.Keep(p); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(file, []byte("two\n"), 0o644)
	os.RemoveAll(folder)
	os.Remove(link)
	os.Symlink("../other", link)
	os.WriteFile(absent, []byte("created\n"), 0o644)
	if err := run.Finish(); err != nil {
		t.Fatal(err)
	}

	info, err := os.Stat(run.Dir)
	if err != nil || info.Mode().Perm() != 0o700 || !strings.HasPrefix(run.Dir, filepath.Join(s.Root, "make_global")+string(filepath.Separator)) {
		t.Fatalf("run dir %s: %v %v", run.Dir, info, err)
	}
	var manifest struct{ Paths []struct{ Path string } }
	body, _ := os.ReadFile(filepath.Join(run.Dir, "manifest.json"))
	if json.Unmarshal(body, &manifest) != nil || len(manifest.Paths) != 4 {
		t.Fatalf("manifest %s (the second Keep of the same file must record nothing)", body)
	}

	restoreID, err := s.Restore(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := hashes(t, file, folder, link, absent); strings.Join(got, "|") != strings.Join(before, "|") {
		t.Fatalf("after restore %v, want %v", got, before)
	}
	runs, _ := s.List()
	if len(runs) != 2 || runs[0].ID != restoreID || runs[0].Action != "restore" || runs[1].RestoredBy != restoreID {
		t.Fatalf("runs %+v", runs)
	}
	if _, err := s.Restore(run.ID); err == nil {
		t.Fatal("restored the same run twice")
	}
}

func TestRestoreRefusesWhenAPathChangedAfterTheRun(t *testing.T) {
	s := newStore(t)
	file := filepath.Join(t.TempDir(), "SKILL.md")
	os.WriteFile(file, []byte("one\n"), 0o644)
	run, _ := s.Begin("make_global", nil, catalog.Snapshot{})
	run.Keep(file)
	os.WriteFile(file, []byte("two\n"), 0o644)
	run.Finish()
	os.WriteFile(file, []byte("edited later\n"), 0o644)
	plan, err := s.PlanRestore(run.ID)
	if err != nil || len(plan.Conflicts) != 1 || plan.Conflicts[0] != file {
		t.Fatalf("plan %+v, %v", plan, err)
	}
	if _, err := s.Restore(run.ID); err == nil || !strings.Contains(err.Error(), file) {
		t.Fatalf("restore over a later edit: %v", err)
	}
	if body, _ := os.ReadFile(file); string(body) != "edited later\n" {
		t.Fatalf("file changed: %q", body)
	}
}

func TestAbortPutsKeptPathsBackImmediately(t *testing.T) {
	s := newStore(t)
	file := filepath.Join(t.TempDir(), "SKILL.md")
	os.WriteFile(file, []byte("one\n"), 0o644)
	run, _ := s.Begin("make_global", nil, catalog.Snapshot{})
	run.Keep(file)
	os.WriteFile(file, []byte("half-written\n"), 0o644)
	if err := run.Abort(); err != nil {
		t.Fatal(err)
	}
	if body, _ := os.ReadFile(file); string(body) != "one\n" {
		t.Fatalf("abort left %q", body)
	}
	info, _ := s.Get(run.ID)
	if info.RestoredBy != "abort" {
		t.Fatalf("run %+v", info)
	}
}

func TestRestoreBringsBackTheCatalogRows(t *testing.T) {
	s := newStore(t)
	c := s.Catalog
	src, _ := c.AddSource(catalog.Source{Kind: "scan", Label: "this machine"})
	ref, _ := c.PutVersion(catalog.NewVersion{Key: "skill:release-notes", Kind: "skill", Name: "release-notes", Files: []catalog.File{{Path: "SKILL.md", Content: []byte("x")}}, Origin: catalog.Origin{SourceID: src, Path: "/x"}})
	global, _ := c.GlobalWorkspace()
	keys := []catalog.PlacementKey{{ItemID: ref.ItemID, WorkspaceID: global}}
	snap, _ := c.SnapshotPlacements(keys, nil)
	run, _ := s.Begin("make_global", nil, snap)
	id, err := c.SavePlacement(catalog.PlacementChange{Placement: catalog.Placement{ItemID: ref.ItemID, WorkspaceID: global, State: "active", VersionID: ref.VersionID}})
	if err != nil {
		t.Fatal(err)
	}
	if err := run.Finish(); err != nil {
		t.Fatal(err)
	}
	if p, err := c.Placement(ref.ItemID, global); err != nil || p.ID != id {
		t.Fatalf("placement before restore: %+v, %v", p, err)
	}
	if _, err := s.Restore(run.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Placement(ref.ItemID, global); err == nil {
		t.Fatal("placement created by the restored run still exists")
	}
}

func TestRestoreRefusesWhenTheCatalogRowsChangedAfterTheRun(t *testing.T) {
	s := newStore(t)
	c := s.Catalog
	src, _ := c.AddSource(catalog.Source{Kind: "scan", Label: "this machine"})
	ref, _ := c.PutVersion(catalog.NewVersion{Key: "skill:release-notes", Kind: "skill", Name: "release-notes", Files: []catalog.File{{Path: "SKILL.md", Content: []byte("x")}}, Origin: catalog.Origin{SourceID: src, Path: "/x"}})
	global, _ := c.GlobalWorkspace()
	snap, _ := c.SnapshotPlacements([]catalog.PlacementKey{{ItemID: ref.ItemID, WorkspaceID: global}}, nil)
	run, _ := s.Begin("make_global", nil, snap)
	id, err := c.SavePlacement(catalog.PlacementChange{Placement: catalog.Placement{ItemID: ref.ItemID, WorkspaceID: global, State: "active", VersionID: ref.VersionID}})
	if err != nil {
		t.Fatal(err)
	}
	if err := run.Finish(); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SavePlacement(catalog.PlacementChange{Placement: catalog.Placement{ID: id, ItemID: ref.ItemID, WorkspaceID: global, State: "inactive", VersionID: ref.VersionID}}); err != nil {
		t.Fatal(err)
	}
	plan, err := s.PlanRestore(run.ID)
	if err != nil || len(plan.Conflicts) != 1 || plan.Conflicts[0] != "catalog rows" {
		t.Fatalf("plan %+v, %v", plan, err)
	}
	if _, err := s.Restore(run.ID); err == nil {
		t.Fatal("restored over later catalog changes")
	}
	if p, _ := c.Placement(ref.ItemID, global); p.State != "inactive" {
		t.Fatalf("placement changed by a refused restore: %+v", p)
	}
}

func TestKeepStoresALinkWithItsRawTargetAndNeverFollowsIt(t *testing.T) {
	s := newStore(t)
	home := t.TempDir()
	target := filepath.Join(home, "elsewhere")
	os.MkdirAll(target, 0o755)
	os.WriteFile(filepath.Join(target, "SKILL.md"), []byte("theirs\n"), 0o644)
	link := filepath.Join(home, "skills")
	os.Symlink("elsewhere", link)
	run, _ := s.Begin("make_global", nil, catalog.Snapshot{})
	if err := run.Keep(link); err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(run.Dir, "files", "1")
	info, err := os.Lstat(backup)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("backup %v, %v", info, err)
	}
	if got, _ := os.Readlink(backup); got != "elsewhere" {
		t.Fatalf("backup target %q", got)
	}
	if body, _ := os.ReadFile(filepath.Join(target, "SKILL.md")); string(body) != "theirs\n" {
		t.Fatalf("target touched: %q", body)
	}
}

func treeHash(t *testing.T, path string) string {
	t.Helper()
	h, err := envfs.TreeHash(path)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestRestoreRefusesWhenAnAbsentPathsParentBecameALink(t *testing.T) {
	s := newStore(t)
	home := t.TempDir()
	skills := filepath.Join(home, "skills")
	os.MkdirAll(skills, 0o755)
	path := filepath.Join(skills, "release-notes")
	run, _ := s.Begin("make_global", nil, catalog.Snapshot{})
	if err := run.Keep(path); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(path, 0o755)
	os.WriteFile(filepath.Join(path, "SKILL.md"), []byte("x\n"), 0o644)
	if err := run.Finish(); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(home, "other-repo", "skills")
	os.MkdirAll(filepath.Dir(other), 0o755)
	if err := os.Rename(skills, other); err != nil {
		t.Fatal(err)
	}
	os.Symlink(other, skills)
	want := treeHash(t, other)
	if _, err := s.Restore(run.ID); err == nil || !strings.Contains(err.Error(), "linked to") {
		t.Fatalf("restore through a linked parent: %v", err)
	}
	if got := treeHash(t, other); got != want {
		t.Fatal("link target changed")
	}
}

func TestRestoreRefusesWhenAKeptFilesGrandparentBecameALink(t *testing.T) {
	s := newStore(t)
	home := t.TempDir()
	file := filepath.Join(home, "a", "b", "SKILL.md")
	os.MkdirAll(filepath.Dir(file), 0o755)
	os.WriteFile(file, []byte("one\n"), 0o644)
	run, _ := s.Begin("make_global", nil, catalog.Snapshot{})
	if err := run.Keep(file); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(file, []byte("two\n"), 0o644)
	if err := run.Finish(); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(home, "other-repo", "a")
	os.MkdirAll(filepath.Dir(other), 0o755)
	if err := os.Rename(filepath.Join(home, "a"), other); err != nil {
		t.Fatal(err)
	}
	os.Symlink(other, filepath.Join(home, "a"))
	want := treeHash(t, other)
	if _, err := s.Restore(run.ID); err == nil || !strings.Contains(err.Error(), "linked to") {
		t.Fatalf("restore through a linked grandparent: %v", err)
	}
	if got := treeHash(t, other); got != want {
		t.Fatal("link target changed")
	}
}

func TestRestoreRefusesAPathEditedAfterThePlan(t *testing.T) {
	s := newStore(t)
	file := filepath.Join(t.TempDir(), "SKILL.md")
	os.WriteFile(file, []byte("one\n"), 0o644)
	run, _ := s.Begin("make_global", nil, catalog.Snapshot{})
	run.Keep(file)
	os.WriteFile(file, []byte("two\n"), 0o644)
	run.Finish()
	s.beforeWrites = func() { os.WriteFile(file, []byte("edited meanwhile\n"), 0o644) }
	if _, err := s.Restore(run.ID); err == nil || !strings.Contains(err.Error(), file) {
		t.Fatalf("restore over an edit after the plan: %v", err)
	}
	if body, _ := os.ReadFile(file); string(body) != "edited meanwhile\n" {
		t.Fatalf("file changed: %q", body)
	}
	if info, _ := s.Get(run.ID); info.RestoredBy != "" {
		t.Fatalf("claim kept after a refused restore: %+v", info)
	}
}

func TestRestoreRefusesCatalogRowsChangedAfterThePlan(t *testing.T) {
	s := newStore(t)
	c := s.Catalog
	src, _ := c.AddSource(catalog.Source{Kind: "scan", Label: "this machine"})
	ref, _ := c.PutVersion(catalog.NewVersion{Key: "skill:release-notes", Kind: "skill", Name: "release-notes", Files: []catalog.File{{Path: "SKILL.md", Content: []byte("x")}}, Origin: catalog.Origin{SourceID: src, Path: "/x"}})
	global, _ := c.GlobalWorkspace()
	snap, _ := c.SnapshotPlacements([]catalog.PlacementKey{{ItemID: ref.ItemID, WorkspaceID: global}}, nil)
	run, _ := s.Begin("make_global", nil, snap)
	id, _ := c.SavePlacement(catalog.PlacementChange{Placement: catalog.Placement{ItemID: ref.ItemID, WorkspaceID: global, State: "active", VersionID: ref.VersionID}})
	run.Finish()
	s.beforeWrites = func() {
		c.SavePlacement(catalog.PlacementChange{Placement: catalog.Placement{ID: id, ItemID: ref.ItemID, WorkspaceID: global, State: "inactive", VersionID: ref.VersionID}})
	}
	if _, err := s.Restore(run.ID); err == nil || !strings.Contains(err.Error(), "catalog rows") {
		t.Fatalf("restore over a catalog change after the plan: %v", err)
	}
	if p, _ := c.Placement(ref.ItemID, global); p.State != "inactive" {
		t.Fatalf("placement changed by a refused restore: %+v", p)
	}
}

func TestSecondRestoreIsRefusedWhileTheFirstHoldsTheClaim(t *testing.T) {
	s := newStore(t)
	file := filepath.Join(t.TempDir(), "SKILL.md")
	os.WriteFile(file, []byte("one\n"), 0o644)
	run, _ := s.Begin("make_global", nil, catalog.Snapshot{})
	run.Keep(file)
	os.WriteFile(file, []byte("two\n"), 0o644)
	run.Finish()
	var innerID string
	var innerErr error
	s.beforeWrites = func() {
		inner := s
		inner.beforeWrites = nil
		innerID, innerErr = inner.Restore(run.ID)
	}
	_, err := s.Restore(run.ID)
	if innerErr != nil {
		t.Fatal(innerErr)
	}
	if err == nil || !strings.Contains(err.Error(), "being restored or was already restored") {
		t.Fatalf("second restore past the plan: %v", err)
	}
	if info, _ := s.Get(run.ID); info.RestoredBy != innerID {
		t.Fatalf("run %+v, want restored by %s", info, innerID)
	}
	if body, _ := os.ReadFile(file); string(body) != "one\n" {
		t.Fatalf("file %q", body)
	}
}

func TestRestoreAfterTheActionRemovedTheKeptPathsFolder(t *testing.T) {
	s := newStore(t)
	dir := filepath.Join(t.TempDir(), "skills", "release-notes")
	file := filepath.Join(dir, "SKILL.md")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(file, []byte("one\n"), 0o644)
	run, _ := s.Begin("remove", nil, catalog.Snapshot{})
	if err := run.Keep(file); err != nil {
		t.Fatal(err)
	}
	os.RemoveAll(dir)
	if err := run.Finish(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Restore(run.ID); err != nil {
		t.Fatal(err)
	}
	if body, _ := os.ReadFile(file); string(body) != "one\n" {
		t.Fatalf("file %q", body)
	}
}

func TestAbortAfterTheActionRemovedTheKeptPathsFolder(t *testing.T) {
	s := newStore(t)
	dir := filepath.Join(t.TempDir(), "skills", "release-notes")
	file := filepath.Join(dir, "SKILL.md")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(file, []byte("one\n"), 0o644)
	run, _ := s.Begin("remove", nil, catalog.Snapshot{})
	if err := run.Keep(file); err != nil {
		t.Fatal(err)
	}
	os.RemoveAll(dir)
	if err := run.Abort(); err != nil {
		t.Fatal(err)
	}
	if body, _ := os.ReadFile(file); string(body) != "one\n" {
		t.Fatalf("file %q", body)
	}
}

func TestARefusalBeforeAnyWriteMarksTheNewRunAbortedWithoutPuttingBack(t *testing.T) {
	s := newStore(t)
	file := filepath.Join(t.TempDir(), "SKILL.md")
	os.WriteFile(file, []byte("one\n"), 0o644)
	run, _ := s.Begin("make_global", nil, catalog.Snapshot{})
	run.Keep(file)
	os.WriteFile(file, []byte("two\n"), 0o644)
	run.Finish()
	s.beforeWrites = func() { os.WriteFile(file, []byte("edited meanwhile\n"), 0o644) }
	s.afterPutBack = func(path string) { t.Errorf("put back %s after a refusal before any write", path) }
	if _, err := s.Restore(run.ID); err == nil {
		t.Fatal("restore over an edit after the plan")
	}
	runs, _ := s.List()
	if len(runs) != 2 || runs[0].Action != "restore" || runs[0].RestoredBy != "abort" {
		t.Fatalf("runs %+v", runs)
	}
}

func TestGetUnknownRunIsNotFound(t *testing.T) {
	if _, err := newStore(t).Get("20261203T000000Z-000000"); !errors.Is(err, catalog.ErrNotFound) {
		t.Fatalf("unknown run: %v", err)
	}
}

func TestRestoreOfARunStoredBeforePinsExistedKeepsThePlacementFollowing(t *testing.T) {
	s := newStore(t)
	c := s.Catalog
	src, _ := c.AddSource(catalog.Source{Kind: "scan", Label: "this machine"})
	ref, _ := c.PutVersion(catalog.NewVersion{Key: "skill:release-notes", Kind: "skill", Name: "release-notes", Files: []catalog.File{{Path: "SKILL.md", Content: []byte("x")}}, Origin: catalog.Origin{SourceID: src, Path: "/x"}})
	global, _ := c.GlobalWorkspace()
	id, err := c.SavePlacement(catalog.PlacementChange{Placement: catalog.Placement{ItemID: ref.ItemID, WorkspaceID: global, State: "active", VersionID: ref.VersionID}})
	if err != nil {
		t.Fatal(err)
	}
	keys := []catalog.PlacementKey{{ItemID: ref.ItemID, WorkspaceID: global}}
	snap, _ := c.SnapshotPlacements(keys, nil)
	run, _ := s.Begin("remove", nil, snap)
	if _, err := c.SavePlacement(catalog.PlacementChange{Placement: catalog.Placement{ID: id, ItemID: ref.ItemID, WorkspaceID: global, State: "inactive", VersionID: ref.VersionID}}); err != nil {
		t.Fatal(err)
	}
	if err := run.Finish(); err != nil {
		t.Fatal(err)
	}
	pre4a := regexp.MustCompile(`,"(Follow|Pinned)":(true|false)`)
	if _, err := s.db().Exec(`UPDATE catalog_backup_runs SET db_before=?, db_after=? WHERE run=?`,
		pre4a.ReplaceAllString(mustColumn(t, s, "db_before", run.ID), ""), pre4a.ReplaceAllString(mustColumn(t, s, "db_after", run.ID), ""), run.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Restore(run.ID); err != nil {
		t.Fatal(err)
	}
	p, err := c.Placement(ref.ItemID, global)
	if err != nil || p.State != "active" || p.Pinned {
		t.Fatalf("restored placement %+v, %v", p, err)
	}
}

func mustColumn(t *testing.T, s Store, column, run string) string {
	t.Helper()
	var v string
	if err := s.db().QueryRow(`SELECT `+column+` FROM catalog_backup_runs WHERE run=?`, run).Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}
func TestSkillRunsStoreNoEntriesKeySoOlderRunsStillRestore(t *testing.T) {
	s := newStore(t)
	c := s.Catalog
	src, _ := c.AddSource(catalog.Source{Kind: "scan", Label: "this machine"})
	ref, _ := c.PutVersion(catalog.NewVersion{Key: "skill:release-notes", Kind: "skill", Name: "release-notes", Files: []catalog.File{{Path: "SKILL.md", Content: []byte("x")}}, Origin: catalog.Origin{SourceID: src, Path: "/x"}})
	global, _ := c.GlobalWorkspace()
	keys := []catalog.PlacementKey{{ItemID: ref.ItemID, WorkspaceID: global}}
	snap, _ := c.SnapshotPlacements(keys, nil)
	run, _ := s.Begin("make_global", nil, snap)
	if _, err := c.SavePlacement(catalog.PlacementChange{Placement: catalog.Placement{ItemID: ref.ItemID, WorkspaceID: global, State: "active", VersionID: ref.VersionID}}); err != nil {
		t.Fatal(err)
	}
	if err := run.Finish(); err != nil {
		t.Fatal(err)
	}
	for _, col := range []string{"db_before", "db_after"} {
		for _, key := range []string{"Entries", "Blocks"} {
			if strings.Contains(mustColumn(t, s, col, run.ID), key) {
				t.Fatalf("%s names %s", col, key)
			}
		}
	}
	if _, err := s.Restore(run.ID); err != nil {
		t.Fatal(err)
	}
}

func TestRestoreOfAHookRunPutsItsEntryRowsBack(t *testing.T) {
	s := newStore(t)
	c := s.Catalog
	src, _ := c.AddSource(catalog.Source{Kind: "scan", Label: "this machine"})
	ref, _ := c.PutVersion(catalog.NewVersion{Key: "hook:a.sh", Kind: "hook", Name: "a.sh", Files: []catalog.File{{Path: "a.sh", Mode: 0o755, Content: []byte("x")}}, Origin: catalog.Origin{SourceID: src, Path: "/x"}})
	global, _ := c.GlobalWorkspace()
	keys := []catalog.PlacementKey{{ItemID: ref.ItemID, WorkspaceID: global}}
	snap, _ := c.SnapshotPlacements(keys, nil)
	run, _ := s.Begin("make_global", nil, snap)
	row := catalog.ConfigEntry{Tool: "Claude", Config: "/fixture/settings.json", Event: "Stop", Entry: `{"command":"/x"}`, Active: true}
	if _, err := c.SavePlacement(catalog.PlacementChange{Placement: catalog.Placement{ItemID: ref.ItemID, WorkspaceID: global, State: "active", VersionID: ref.VersionID}, Entries: []catalog.ConfigEntry{row}}); err != nil {
		t.Fatal(err)
	}
	if err := run.Finish(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Restore(run.ID); err != nil {
		t.Fatalf("restore of a run that created entry rows: %v", err)
	}
	if _, err := c.EntryOwner(row.Config, row.Event, row.Matcher, row.Entry); err != catalog.ErrNotFound {
		t.Fatalf("entry still owned after restore: %v", err)
	}
}

func TestRestoreOfARuleRunPutsItsBlockRowsBack(t *testing.T) {
	s := newStore(t)
	c := s.Catalog
	src, _ := c.AddSource(catalog.Source{Kind: "scan", Label: "this machine"})
	ref, _ := c.PutVersion(catalog.NewVersion{Key: "rule:RULES.md#a", Kind: "rule", Name: "RULES.md#a", Files: []catalog.File{{Path: "a.md", Mode: 0o644, Content: []byte("# A\n")}}, Origin: catalog.Origin{SourceID: src, Path: "/x"}})
	global, _ := c.GlobalWorkspace()
	keys := []catalog.PlacementKey{{ItemID: ref.ItemID, WorkspaceID: global}}
	snap, _ := c.SnapshotPlacements(keys, nil)
	run, _ := s.Begin("make_global", nil, snap)
	row := catalog.RuleBlock{Tools: []string{"Codex"}, Target: "/fixture/AGENTS.md", Key: "rule:RULES.md#a", Block: "b", Active: true}
	if _, err := c.SavePlacement(catalog.PlacementChange{Placement: catalog.Placement{ItemID: ref.ItemID, WorkspaceID: global, State: "active", VersionID: ref.VersionID}, Blocks: []catalog.RuleBlock{row}}); err != nil {
		t.Fatal(err)
	}
	if err := run.Finish(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Restore(run.ID); err != nil {
		t.Fatalf("restore of a run that created block rows: %v", err)
	}
	if _, err := c.BlockOwner(row.Target, row.Key); err != catalog.ErrNotFound {
		t.Fatalf("block still owned after restore: %v", err)
	}
}

func TestReleasedPathIsNotPutBackOnAbort(t *testing.T) {
	s := newStore(t)
	dir := t.TempDir()
	written, foreign := filepath.Join(dir, "a.md"), filepath.Join(dir, "MEMORY.md")
	os.WriteFile(written, []byte("one\n"), 0o644)
	os.WriteFile(foreign, []byte("index\n"), 0o644)
	run, _ := s.Begin("add_to_project", nil, catalog.Snapshot{})
	run.Keep(written)
	os.WriteFile(written, []byte("ours\n"), 0o644)
	run.Keep(foreign)
	os.WriteFile(foreign, []byte("index\nwritten by another process\n"), 0o644)
	if err := run.Release(written); err == nil {
		t.Fatal("released a path that is not the last kept")
	}
	if err := run.Release(foreign); err != nil {
		t.Fatal(err)
	}
	if err := run.Abort(); err != nil {
		t.Fatal(err)
	}
	if body, _ := os.ReadFile(written); string(body) != "one\n" {
		t.Fatalf("kept path not put back: %q", body)
	}
	if body, _ := os.ReadFile(foreign); string(body) != "index\nwritten by another process\n" {
		t.Fatalf("released path overwritten: %q", body)
	}
}
