package environment

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"appraisal/internal/api"
	"appraisal/internal/catalog"
	"github.com/Duro-Labs/project-appraisal/agent-inventory/scan"
)

func (f *fixture) memoryFolders(ws int64) ([]memoryFolder, []string, string) {
	f.t.Helper()
	info, err := f.c.WorkspaceInfo(ws)
	if err != nil {
		f.t.Fatal(err)
	}
	folders, warnings, refused, err := f.env.memoryFolders(info)
	if err != nil {
		f.t.Fatal(err)
	}
	return folders, warnings, refused
}

func (f *fixture) memoryDir(root string) string {
	return filepath.Join(f.homes.Claude, "projects", scan.ClaudeProjectName(root), "memory")
}

func TestMemoryFoldersShareOneFolderAcrossWorktrees(t *testing.T) {
	f := newFixture(t)
	repo, worktree := repoWithWorktree(t)
	folders, _, refused := f.memoryFolders(f.project(repo, worktree))
	if refused != "" {
		t.Fatal(refused)
	}
	realRepo, _ := filepath.EvalSymlinks(repo)
	if len(folders) != 1 || folders[0].dir != f.memoryDir(realRepo) && folders[0].dir != f.memoryDir(repo) {
		t.Fatalf("folders %+v", folders)
	}
	if folders[0].index != filepath.Join(folders[0].dir, "MEMORY.md") {
		t.Fatalf("index %s", folders[0].index)
	}
}

func TestMemoryFoldersOnePerClone(t *testing.T) {
	f := newFixture(t)
	a, _ := repoWithWorktree(t)
	b, _ := repoWithWorktree(t)
	folders, _, refused := f.memoryFolders(f.project(a, b))
	if refused != "" || len(folders) != 2 {
		t.Fatalf("folders %+v %s", folders, refused)
	}
}

func TestMemoryFoldersPlainDirectoryAndMissingPath(t *testing.T) {
	f := newFixture(t)
	dir := filepath.Join(t.TempDir(), "notes.app")
	os.MkdirAll(dir, 0o755)
	gone := filepath.Join(t.TempDir(), "gone")
	folders, warnings, refused := f.memoryFolders(f.project(dir, gone))
	if refused != "" || len(folders) != 1 || folders[0].dir != f.memoryDir(dir) || folders[0].root != dir {
		t.Fatalf("folders %+v %s", folders, refused)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], gone) {
		t.Fatalf("warnings %q", warnings)
	}
}

func TestMemoryFoldersRefusals(t *testing.T) {
	f := newFixture(t)
	if _, _, refused := f.memoryFolders(f.global); !strings.Contains(refused, "no global memory folder") {
		t.Fatalf("global: %q", refused)
	}

	long := filepath.Join(t.TempDir(), strings.Repeat("x", 210))
	os.MkdirAll(long, 0o755)
	if _, _, refused := f.memoryFolders(f.project(long)); !strings.Contains(refused, "longer than") {
		t.Fatalf("long key: %q", refused)
	}

	f = newFixture(t)
	dir := filepath.Join(t.TempDir(), "app")
	os.MkdirAll(filepath.Join(dir, ".claude"), 0o755)
	os.WriteFile(filepath.Join(dir, ".claude", "settings.local.json"), []byte(`{"autoMemoryDirectory":"~/elsewhere"}`), 0o644)
	if _, _, refused := f.memoryFolders(f.project(dir)); !strings.Contains(refused, "autoMemoryDirectory") {
		t.Fatalf("moved folder: %q", refused)
	}

	f = newFixture(t)
	plain := filepath.Join(t.TempDir(), "plain")
	os.MkdirAll(plain, 0o755)
	elsewhere := t.TempDir()
	if err := os.Symlink(elsewhere, filepath.Join(f.homes.Claude, "projects")); err != nil {
		t.Fatal(err)
	}
	if _, _, refused := f.memoryFolders(f.project(plain)); !strings.Contains(refused, "linked to") {
		t.Fatalf("linked parent: %q", refused)
	}
}

const deployLine = "- [Deploy notes](deploy-notes.md) — How deploys are run"

func TestAddMemoryWritesFileAndIndexLine(t *testing.T) {
	h := newMemHome(t)
	ref := h.memory("deploy-notes.md", deployNotes)
	res := h.add(ref.ItemID, false)
	if got := h.read("deploy-notes.md"); got != deployNotes {
		t.Fatalf("file %q", got)
	}
	if info, _ := os.Stat(filepath.Join(h.dir, "deploy-notes.md")); info.Mode().Perm() != 0o644 {
		t.Fatalf("mode %v", info.Mode())
	}
	if got := h.read("MEMORY.md"); got != deployLine+"\n" {
		t.Fatalf("index %q", got)
	}
	p, _ := h.c.Placement(ref.ItemID, h.ws)
	lines, _ := h.c.MemoryLines(p.ID)
	if len(lines) != 1 || !lines[0].Created || !lines[0].Active || lines[0].Line != deployLine || lines[0].File != "deploy-notes.md" {
		t.Fatalf("lines %+v", lines)
	}
	n := len(res.Changes)
	if res.Run == "" || n != 5 || res.Changes[0].Op != "mkdir" || res.Changes[n-2].Op != "memory_file" || res.Changes[n-1].Op != "memory_index" {
		t.Fatalf("changes %+v", res.Changes)
	}
}

func TestAddMemoryKeepsOtherFilesAndLines(t *testing.T) {
	h := newMemHome(t)
	ref := h.memory("deploy-notes.md", deployNotes)
	h.write("other.md", "---\nname: Other\n---\nnot in the catalog\n")
	index := "# Project memory\n\nAsk before deploying on Fridays.\n- [Other](other.md) — hand-added\n"
	h.write("MEMORY.md", index)
	before := tree(t, h.dir)
	h.add(ref.ItemID, false)
	if got := h.read("other.md"); got != "---\nname: Other\n---\nnot in the catalog\n" {
		t.Fatalf("other.md %q", got)
	}
	if got := h.read("MEMORY.md"); got != index+deployLine+"\n" {
		t.Fatalf("index %q", got)
	}
	h.remove(ref.ItemID, false)
	sameTree(t, "folder after deactivate", before, tree(t, h.dir))
}

func TestDeactivateRestoresFolderByteForByte(t *testing.T) {
	h := newMemHome(t)
	ref := h.memory("deploy-notes.md", deployNotes)
	os.MkdirAll(h.dir, 0o755)
	before := tree(t, h.dir)
	h.add(ref.ItemID, false)
	h.remove(ref.ItemID, false)
	sameTree(t, "folder", before, tree(t, h.dir))
	if _, err := os.Stat(h.index); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("created index left behind: %v", err)
	}
	h.add(ref.ItemID, false)
	if got := h.read("MEMORY.md"); got != deployLine+"\n" {
		t.Fatalf("index after re-adding %q", got)
	}
}

func TestRoundTripRestoresLinePosition(t *testing.T) {
	h := newMemHome(t)
	ref := h.memory("deploy-notes.md", deployNotes)
	h.add(ref.ItemID, false)
	index := "# Notes\n" + deployLine + "\nhand line\n"
	os.WriteFile(h.index, []byte(index), 0o644)
	h.remove(ref.ItemID, false)
	if got := h.read("MEMORY.md"); got != "# Notes\nhand line\n" {
		t.Fatalf("after remove %q", got)
	}
	h.add(ref.ItemID, false)
	if got := h.read("MEMORY.md"); got != index {
		t.Fatalf("after re-adding %q, want %q", got, index)
	}
}

func TestDeactivateRemovesRewordedLine(t *testing.T) {
	h := newMemHome(t)
	ref := h.memory("deploy-notes.md", deployNotes)
	h.add(ref.ItemID, false)
	os.WriteFile(h.index, []byte("- [Deploys](deploy-notes.md) — reworded by a session\nkeep\n"), 0o644)
	res := h.remove(ref.ItemID, true)
	if !strings.Contains(res.Changes[len(res.Changes)-1].Detail, "reworded") {
		t.Fatalf("dry run %+v", res.Changes)
	}
	h.remove(ref.ItemID, false)
	if got := h.read("MEMORY.md"); got != "keep\n" {
		t.Fatalf("index %q", got)
	}
	p, _ := h.c.Placement(ref.ItemID, h.ws)
	if lines, _ := h.c.MemoryLines(p.ID); len(lines) != 1 || lines[0].Active || lines[0].Line != "- [Deploys](deploy-notes.md) — reworded by a session" {
		t.Fatalf("lines %+v", lines)
	}
}

func TestDeactivateRefusesChangedFile(t *testing.T) {
	h := newMemHome(t)
	ref := h.memory("deploy-notes.md", deployNotes)
	h.add(ref.ItemID, false)
	h.write("deploy-notes.md", deployNotes+"A session added this.\n")
	res, err := h.env.Deactivate(api.ActionRequest{Action: api.ActionDeactivate, ItemID: ref.ItemID, WorkspaceID: h.ws})
	if err != nil || !strings.Contains(res.Refused, driftRefusal) {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestActivateRefusesForeignSameNameFile(t *testing.T) {
	h := newMemHome(t)
	ref := h.memory("deploy-notes.md", deployNotes)
	h.write("deploy-notes.md", "written by a session\n")
	res, err := h.env.Activate(api.ActionRequest{Action: api.ActionAddToProject, ItemID: ref.ItemID, WorkspaceID: h.ws})
	if err != nil || !strings.Contains(res.Refused, "is not managed") {
		t.Fatalf("%+v %v", res, err)
	}
	if got := h.read("deploy-notes.md"); got != "written by a session\n" {
		t.Fatalf("overwritten: %q", got)
	}
}

func TestActivateClaimsIdenticalFileAndLine(t *testing.T) {
	h := newMemHome(t)
	ref := h.memory("deploy-notes.md", deployNotes)
	h.write("deploy-notes.md", deployNotes)
	h.write("MEMORY.md", "- [Deploys](deploy-notes.md) — a session's words\n")
	before := tree(t, h.dir)
	res := h.add(ref.ItemID, false)
	sameTree(t, "folder", before, tree(t, h.dir))
	if len(res.Changes) != 2 || res.Changes[0].Op != "claim_memory" || res.Changes[1].Op != "claim_line" {
		t.Fatalf("changes %+v", res.Changes)
	}
	if res.Backups == nil || len(res.Backups) != 0 {
		t.Fatalf("backups %+v", res.Backups)
	}
}

func TestMemoryRefusals(t *testing.T) {
	h := newMemHome(t)
	ref := h.memory("deploy-notes.md", deployNotes)
	if res, _ := h.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID}); !strings.Contains(res.Refused, "no global memory folder") {
		t.Fatalf("global: %+v", res)
	}
	if res, _ := h.env.Activate(api.ActionRequest{Action: api.ActionAddToProject, ItemID: ref.ItemID, WorkspaceID: h.ws, Tools: []string{"Codex"}}); !strings.Contains(res.Refused, "Codex keeps memories") {
		t.Fatalf("codex: %+v", res)
	}
	two, _ := h.c.PutVersion(catalog.NewVersion{Key: "repo:github.com/example-org/example-app:.claude/memory/two.md", Kind: "memory", Name: "two.md", Tools: []string{"Claude"},
		Files: []catalog.File{{Path: "two.md", Mode: 0o644, Content: []byte("a\n")}, {Path: "extra.md", Mode: 0o644, Content: []byte("b\n")}}, Origin: catalog.Origin{SourceID: h.src, Path: "/fixture/two.md"}})
	if res, _ := h.env.Activate(api.ActionRequest{Action: api.ActionAddToProject, ItemID: two.ItemID, WorkspaceID: h.ws}); !strings.Contains(res.Refused, "one file") {
		t.Fatalf("two files: %+v", res)
	}
	index := h.memory("MEMORY.md", "- [x](x.md)\n")
	if res, _ := h.env.Activate(api.ActionRequest{Action: api.ActionAddToProject, ItemID: index.ItemID, WorkspaceID: h.ws}); !strings.Contains(res.Refused, "MEMORY.md") {
		t.Fatalf("index as item: %+v", res)
	}
}

func TestDryRunWritesNothing(t *testing.T) {
	h := newMemHome(t)
	ref := h.memory("deploy-notes.md", deployNotes)
	h.write("MEMORY.md", "hand line\n")
	before := tree(t, h.dir)
	res := h.add(ref.ItemID, true)
	sameTree(t, "folder", before, tree(t, h.dir))
	if _, err := h.c.Placement(ref.ItemID, h.ws); !errors.Is(err, catalog.ErrNotFound) {
		t.Fatalf("placement saved by a dry run: %v", err)
	}
	if res.Digest == "" || len(res.Changes) != 2 {
		t.Fatalf("dry run %+v", res)
	}
}

func TestConcurrentIndexWriteAbortsAndRestores(t *testing.T) {
	h := newMemHome(t)
	ref := h.memory("deploy-notes.md", deployNotes)
	h.write("MEMORY.md", "hand line\n")
	h.env.opHook = func(i int, o op) error {
		if o.Kind == "memory_index" {
			return os.WriteFile(h.index, []byte("hand line\nwritten by a session\n"), 0o644)
		}
		return nil
	}
	if _, err := h.env.Activate(api.ActionRequest{Action: api.ActionAddToProject, ItemID: ref.ItemID, WorkspaceID: h.ws}); err == nil {
		t.Fatal("applied over a concurrent index write")
	}
	if _, err := os.Stat(filepath.Join(h.dir, "deploy-notes.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("memory file left behind: %v", err)
	}
	if got := h.read("MEMORY.md"); got != "hand line\nwritten by a session\n" {
		t.Fatalf("index %q", got)
	}
	if _, err := h.c.Placement(ref.ItemID, h.ws); !errors.Is(err, catalog.ErrNotFound) {
		t.Fatalf("placement saved: %v", err)
	}
}

func TestOverlayShowsMemoryFilePaths(t *testing.T) {
	h := newMemHome(t)
	ref := h.memory("deploy-notes.md", deployNotes)
	h.add(ref.ItemID, false)
	file := filepath.Join(h.dir, "deploy-notes.md")
	items, err := h.env.WorkspaceItems(h.ws)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, it := range items {
		if it.ItemID == ref.ItemID {
			found = true
			if it.State != "active" || len(it.Paths) != 1 || it.Paths[0] != file {
				t.Fatalf("workspace row %+v", it)
			}
		}
	}
	if !found {
		t.Fatal("no workspace row")
	}
	detail, err := h.env.Item(ref.ItemID)
	if err != nil {
		t.Fatal(err)
	}
	if p := detail.Placements[0]; len(p.Paths) != 1 || p.Paths[0] != file || len(p.Locations) != 1 || p.Locations[0] != memoryLocation {
		t.Fatalf("placement %+v", p)
	}
}
