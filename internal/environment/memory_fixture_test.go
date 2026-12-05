package environment

import (
	"os"
	"path/filepath"
	"testing"

	"appraisal/internal/api"
	"appraisal/internal/catalog"
)

const deployNotes = "---\nname: Deploy notes\ndescription: How deploys are run\nmetadata:\n  type: project\n---\n\nDeploys go through the release branch.\n"

type memHome struct {
	*fixture
	repo, worktree string
	ws             int64
	dir, index     string
}

func newMemHome(t *testing.T) *memHome {
	t.Helper()
	f := newFixture(t)
	repo, worktree := repoWithWorktree(t)
	h := &memHome{fixture: f, repo: repo, worktree: worktree, ws: f.project(repo, worktree)}
	folders, _, refused := f.memoryFolders(h.ws)
	if refused != "" || len(folders) != 1 {
		t.Fatalf("folders %+v %s", folders, refused)
	}
	h.dir, h.index = folders[0].dir, folders[0].index
	return h
}

func (h *memHome) memory(name, body string) catalog.Ref {
	h.t.Helper()
	ref, err := h.c.PutVersion(catalog.NewVersion{Key: "repo:github.com/example-org/example-app:.claude/memory/" + name, Kind: "memory", Name: name,
		Tools: []string{"Claude"}, Files: []catalog.File{{Path: name, Mode: 0o644, Content: []byte(body)}},
		Origin: catalog.Origin{SourceID: h.src, Path: filepath.Join(h.dir, name), Workspace: "repo:github.com/example-org/example-app"}})
	if err != nil {
		h.t.Fatal(err)
	}
	return ref
}

func (h *memHome) write(name, body string) {
	h.t.Helper()
	if err := os.MkdirAll(h.dir, 0o755); err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.dir, name), []byte(body), 0o644); err != nil {
		h.t.Fatal(err)
	}
}

func (h *memHome) read(name string) string {
	h.t.Helper()
	body, err := os.ReadFile(filepath.Join(h.dir, name))
	if err != nil {
		h.t.Fatal(err)
	}
	return string(body)
}

func (h *memHome) add(item int64, dry bool) api.ActionResult {
	h.t.Helper()
	return h.ok(h.env.Activate(api.ActionRequest{Action: api.ActionAddToProject, ItemID: item, WorkspaceID: h.ws, DryRun: dry}))
}

func (h *memHome) remove(item int64, dry bool) api.ActionResult {
	h.t.Helper()
	return h.ok(h.env.Deactivate(api.ActionRequest{Action: api.ActionDeactivate, ItemID: item, WorkspaceID: h.ws, DryRun: dry}))
}
