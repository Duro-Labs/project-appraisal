package environment

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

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

var _ = catalog.ErrNotFound
