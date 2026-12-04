package catalog

import (
	"path/filepath"
	"strings"
	"testing"

	"appraisal/internal/store"
)

func open(t *testing.T) *Catalog {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "appraisal.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	c, err := Open(st.DB())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open(st.DB()); err != nil {
		t.Fatalf("reopening must be idempotent: %v", err)
	}
	return c
}

func TestSourcesAndWorkspaces(t *testing.T) {
	c := open(t)
	first, err := c.AddSource(Source{Kind: "scan", Label: "this machine", Host: "h"})
	if err != nil {
		t.Fatal(err)
	}
	second, _ := c.AddSource(Source{Kind: "import", Label: "teammate", Path: "/tmp/x.json"})
	if first == second {
		t.Fatal("different sources get different IDs")
	}
	global, _ := c.PutWorkspace(Workspace{Name: "Global"})
	main, _ := c.PutWorkspace(Workspace{Path: "/w/app", Remote: "github.com/o/app", Name: "app"})
	tree, _ := c.PutWorkspace(Workspace{Path: "/gittrees/app/feature", Remote: "github.com/o/app"})
	loose, _ := c.PutWorkspace(Workspace{Path: "/w/notes", Name: "notes"})
	if main != tree || main == global || loose == main {
		t.Fatalf("workspace ids: global %d, main %d, worktree %d, loose %d", global, main, tree, loose)
	}
	paths, err := c.WorkspacePaths(main)
	if err != nil || strings.Join(paths, ",") != "/gittrees/app/feature,/w/app" {
		t.Fatalf("paths = %v, %v", paths, err)
	}
	later, _ := c.PutWorkspace(Workspace{Path: "/w/notes", Remote: "github.com/o/notes"})
	if later == loose {
		t.Fatal("a folder that gains a remote joins the remote's workspace")
	}
	if paths, _ := c.WorkspacePaths(loose); len(paths) != 0 {
		t.Fatalf("path must move off the path-keyed workspace: %v", paths)
	}
	var name string
	c.db.QueryRow(`SELECT name FROM catalog_workspaces WHERE id=?`, main).Scan(&name)
	if name != "app" {
		t.Fatalf("name = %q", name)
	}
	if WorkspaceKey("", "") != "global" || WorkspaceKey("/x", "") != "path:/x" || WorkspaceKey("/x", "r") != "r" {
		t.Fatal("WorkspaceKey")
	}
}
