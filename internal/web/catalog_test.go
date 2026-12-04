package web

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"appraisal/internal/api"
	"appraisal/internal/backup"
	"appraisal/internal/catalog"
	"appraisal/internal/environment"
	"appraisal/internal/locations"
	"appraisal/internal/store"
)

func TestCatalogRoutes(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	c, err := catalog.Open(st.DB())
	if err != nil {
		t.Fatal(err)
	}
	skillFile := filepath.Join(t.TempDir(), "a", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(skillFile), 0o755); err != nil || os.WriteFile(skillFile, []byte("# A\n"), 0o644) != nil {
		t.Fatal(err)
	}
	src, err := c.AddSource(catalog.Source{Kind: "scan", Label: "this machine"})
	if err != nil {
		t.Fatal(err)
	}
	global, err := c.PutWorkspace(catalog.Workspace{Name: "Global"})
	if err != nil {
		t.Fatal(err)
	}
	ref, err := c.PutVersion(catalog.NewVersion{Key: "skill:a", Kind: "skill", Name: "a", Tools: []string{"Claude"}, Files: []catalog.File{{Path: "SKILL.md", Content: []byte("# A\n")}}, Origin: catalog.Origin{SourceID: src, Path: skillFile, Workspace: "global"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.ReplaceFindings(src, []catalog.Finding{{Path: skillFile, WorkspaceID: global, Kind: "skill", Name: "a", ItemID: ref.ItemID, VersionID: ref.VersionID}}); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	env := &environment.Env{Catalog: c, Backups: backup.Store{Root: filepath.Join(t.TempDir(), "backups"), Catalog: c}, Homes: locations.Homes{Claude: filepath.Join(home, ".claude"), Codex: filepath.Join(home, ".codex"), Cursor: filepath.Join(home, ".cursor"), Agents: filepath.Join(home, ".agents")}, Host: "h"}
	h := (&Server{Store: st, Threshold: 0.85, Catalog: c, Env: env}).Handler()
	var workspaces []api.Workspace
	w := do(t, h, httptest.NewRequest("GET", "/api/workspaces", nil))
	if err := json.Unmarshal(w.Body.Bytes(), &workspaces); err != nil || w.Code != 200 || len(workspaces) != 1 || !workspaces[0].Global {
		t.Fatalf("workspaces: %d %s err=%v", w.Code, w.Body.String(), err)
	}
	var items []api.WorkspaceItem
	w = do(t, h, httptest.NewRequest("GET", "/api/workspaces/"+strconv.FormatInt(global, 10)+"/items", nil))
	if err := json.Unmarshal(w.Body.Bytes(), &items); err != nil || len(items) != 1 || items[0].State != "unmanaged" {
		t.Fatalf("items: %d %s err=%v", w.Code, w.Body.String(), err)
	}
	var detail api.ItemDetail
	w = do(t, h, httptest.NewRequest("GET", "/api/items/"+strconv.FormatInt(ref.ItemID, 10), nil))
	if err := json.Unmarshal(w.Body.Bytes(), &detail); err != nil || w.Code != 200 || len(detail.Versions) != 1 {
		t.Fatalf("item: %d %s err=%v", w.Code, w.Body.String(), err)
	}
	w = do(t, h, httptest.NewRequest("GET", "/api/blobs/"+detail.Versions[0].Files[0].SHA, nil))
	if w.Code != 200 || w.Body.String() != "# A\n" || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/plain") || w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("blob: %d %q %v", w.Code, w.Body.String(), w.Header())
	}
	for url, code := range map[string]int{"/api/items/abc": 400, "/api/items/999": 404, "/api/blobs/00": 404, "/api/items/1/diff?a=x&b=1": 400} {
		if response := do(t, h, httptest.NewRequest("GET", url, nil)); response.Code != code {
			t.Errorf("%s: %d, want %d", url, response.Code, code)
		}
	}
	if err := c.SetItemSource(ref.ItemID, filepath.Dir(skillFile)); err != nil {
		t.Fatal(err)
	}
	var catalogItems []api.CatalogItem
	w = do(t, h, httptest.NewRequest("GET", "/api/catalog/items?tool=Claude", nil))
	if err := json.Unmarshal(w.Body.Bytes(), &catalogItems); err != nil || len(catalogItems) != 1 || catalogItems[0].Name != "a" || catalogItems[0].Source != filepath.Dir(skillFile) || catalogItems[0].SourceState != "same" || !strings.Contains(w.Body.String(), `"Placements":[]`) {
		t.Fatalf("catalog items: %d %s err=%v", w.Code, w.Body.String(), err)
	}
	if response := do(t, (&Server{Store: st}).Handler(), httptest.NewRequest("GET", "/api/workspaces", nil)); response.Code != 503 {
		t.Fatalf("no catalog: %d", response.Code)
	}
}
