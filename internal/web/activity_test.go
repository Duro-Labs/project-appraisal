package web

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"appraisal/internal/api"
	"appraisal/internal/catalog"
	"appraisal/internal/environment"
	"appraisal/internal/model"
	"appraisal/internal/store"
)

func TestWorkspaceSessionActivityUsesMostSpecificPath(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	root := t.TempDir()
	child := filepath.Join(root, "child")
	if err := os.Mkdir(child, 0o755); err != nil {
		t.Fatal(err)
	}
	sessions := []model.Session{
		{ID: "parent", Provider: "claude", Cwd: root, StartedAt: time.Unix(10, 0), EndedAt: time.Unix(20, 0)},
		{ID: "child", Provider: "codex", Cwd: child, StartedAt: time.Unix(30, 0), EndedAt: time.Unix(40, 0)},
		{ID: "active", Provider: "codex", Cwd: child, StartedAt: time.Unix(50, 0)},
	}
	if err := st.ReplaceFile(store.FileRow{Path: "/fixture/sessions", Provider: "codex"}, sessions); err != nil {
		t.Fatal(err)
	}
	workspaces := []api.Workspace{{ID: 1, Paths: []string{root}}, {ID: 2, Paths: []string{child}}, {ID: 3, Global: true}}
	activity, err := (&Server{Store: st}).workspaceSessionTimes(workspaces)
	if err != nil {
		t.Fatal(err)
	}
	if !activity[1].Equal(time.Unix(20, 0)) || !activity[2].Equal(time.Unix(50, 0)) || !activity[3].IsZero() {
		t.Fatalf("workspace activity = %v", activity)
	}
}

func TestCatalogItemUsesLatestOriginWorkspaceSession(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "appraisal.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	c, err := catalog.Open(st.DB())
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	workspaceID, err := c.PutWorkspace(catalog.Workspace{Path: root, Name: "Example"})
	if err != nil {
		t.Fatal(err)
	}
	sourceID, err := c.AddSource(catalog.Source{Kind: "scan", Label: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	ref, err := c.PutVersion(catalog.NewVersion{Key: "skill:example", Kind: "skill", Name: "example", Files: []catalog.File{{Path: "SKILL.md", Content: []byte("# Example\n")}}, Origin: catalog.Origin{SourceID: sourceID, Path: filepath.Join(root, "SKILL.md"), Workspace: catalog.WorkspaceKey(root, "")}})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.ReplaceFile(store.FileRow{Path: "/fixture/sessions", Provider: "claude"}, []model.Session{{ID: "recent", Provider: "claude", Cwd: root, StartedAt: time.Unix(10, 0), EndedAt: time.Unix(20, 0)}}); err != nil {
		t.Fatal(err)
	}
	h := (&Server{Store: st, Catalog: c, Env: &environment.Env{Catalog: c}}).Handler()
	var workspaces []api.Workspace
	w := do(t, h, httptest.NewRequest("GET", "/api/workspaces", nil))
	if err := json.Unmarshal(w.Body.Bytes(), &workspaces); err != nil || w.Code != 200 || len(workspaces) != 1 || workspaces[0].ID != workspaceID || !workspaces[0].LastSessionAt.Equal(time.Unix(20, 0)) {
		t.Fatalf("workspaces: %d %s err=%v", w.Code, w.Body.String(), err)
	}
	var items []api.CatalogItem
	w = do(t, h, httptest.NewRequest("GET", "/api/catalog/items", nil))
	if err := json.Unmarshal(w.Body.Bytes(), &items); err != nil || w.Code != 200 || len(items) != 1 || items[0].ID != ref.ItemID || !items[0].LastSessionAt.Equal(time.Unix(20, 0)) {
		t.Fatalf("items: %d %s err=%v", w.Code, w.Body.String(), err)
	}
}
