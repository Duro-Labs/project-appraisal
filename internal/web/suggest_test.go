package web

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"appraisal/internal/api"
	"appraisal/internal/catalog"
)

func TestSuggestionsMatchTheWorkspaceFolder(t *testing.T) {
	s, _, item, global := envServer(t)
	proj := t.TempDir()
	os.WriteFile(filepath.Join(proj, "go.mod"), []byte("module example\n"), 0o644)
	ws, err := s.Catalog.PutWorkspace(catalog.Workspace{Path: proj, Name: "app"})
	if err != nil {
		t.Fatal(err)
	}
	s.TagsFile = filepath.Join(t.TempDir(), "tags.tsv")
	os.WriteFile(s.TagsFile, []byte("skill\trelease-notes\tstack:go\tseed\n"), 0o644)
	get := func(id int64) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "/api/workspaces/"+itoa(id)+"/suggestions", nil)
		req.Host = "127.0.0.1:7790"
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, req)
		return w
	}
	w := get(ws)
	var got api.Suggestions
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if got.Folder != proj || len(got.Picks) != 1 || got.Picks[0].ItemID != item || got.Picks[0].Group != "go" || got.Picks[0].Placed || len(got.Picks[0].Tools) == 0 {
		t.Fatalf("%+v", got)
	}
	bare, _ := s.Catalog.PutWorkspace(catalog.Workspace{Path: t.TempDir(), Name: "bare"})
	if w := get(bare); w.Code != 200 || !strings.Contains(w.Body.String(), `"Facts":[]`) {
		t.Fatalf("bare folder: %d %s", w.Code, w.Body)
	}
	if w := get(global); w.Code != 400 {
		t.Fatalf("global: %d %s", w.Code, w.Body)
	}
}
