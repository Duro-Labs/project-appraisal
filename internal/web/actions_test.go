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

func envServer(t *testing.T) (*Server, string, int64, int64) {
	t.Helper()
	home := t.TempDir()
	homes := locations.Homes{Claude: filepath.Join(home, ".claude"), Codex: filepath.Join(home, ".codex"), Cursor: filepath.Join(home, ".cursor"), Agents: filepath.Join(home, ".agents")}
	os.MkdirAll(filepath.Join(homes.Claude, "skills"), 0o755)
	st, err := store.Open(filepath.Join(t.TempDir(), "appraisal.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	c, _ := catalog.Open(st.DB())
	src, _ := c.AddSource(catalog.Source{Kind: "scan", Label: "this machine"})
	ref, err := c.PutVersion(catalog.NewVersion{Key: "skill:release-notes", Kind: "skill", Name: "release-notes", Tools: locations.Tools,
		Files: []catalog.File{{Path: "SKILL.md", Mode: 0o644, Content: []byte("# Release notes\n")}}, Origin: catalog.Origin{SourceID: src, Path: "/x"}})
	if err != nil {
		t.Fatal(err)
	}
	global, _ := c.GlobalWorkspace()
	table := locations.Table{Locations: []locations.Location{{ID: "claude", Kind: "skill", Scope: "global", Dir: "{claude}/skills", Tools: []string{"Claude", "Cursor"}, Confirmed: true}}}
	env := &environment.Env{Catalog: c, Backups: backup.Store{Root: filepath.Join(t.TempDir(), "backups"), Catalog: c}, Table: table, Homes: homes, Host: "h"}
	return &Server{Store: st, Catalog: c, Env: env}, homes.Claude, ref.ItemID, global
}

func postAction(t *testing.T, s *Server, body string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", "/api/actions", strings.NewReader(body))
	req.Host = "127.0.0.1:7790"
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	return w
}

func TestActionsDryRunThenApply(t *testing.T) {
	s, claude, item, global := envServer(t)
	skillMD := filepath.Join(claude, "skills", "release-notes", "SKILL.md")
	w := postAction(t, s, `{"Action":"make_global","DryRun":true,"ItemID":`+itoa(item)+`,"Tools":["Claude"]}`, nil)
	var res api.ActionResult
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &res) != nil || len(res.Changes) == 0 || res.Run != "" {
		t.Fatalf("dry run %d %s", w.Code, w.Body)
	}
	if _, err := os.Stat(skillMD); !os.IsNotExist(err) {
		t.Fatal("dry run wrote a file")
	}
	w = postAction(t, s, `{"Action":"make_global","ItemID":`+itoa(item)+`,"Tools":["Claude"]}`, nil)
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &res) != nil || res.Run == "" {
		t.Fatalf("apply %d %s", w.Code, w.Body)
	}
	if _, err := os.Stat(skillMD); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "/api/backups", nil)
	r.Host = "127.0.0.1:7790"
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, r)
	var runs []api.BackupRun
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &runs) != nil || len(runs) != 1 || runs[0].Run != res.Run {
		t.Fatalf("backups %d %s", rec.Code, rec.Body)
	}
	r = httptest.NewRequest("GET", "/api/workspaces/"+itoa(global)+"/items", nil)
	r.Host = "127.0.0.1:7790"
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, r)
	if !strings.Contains(rec.Body.String(), `"State":"active"`) {
		t.Fatalf("workspace items %s", rec.Body)
	}
}

func TestActionsRejectsBadRequests(t *testing.T) {
	s, _, item, _ := envServer(t)
	if w := postAction(t, s, `{"Action":"explode"}`, nil); w.Code != 400 {
		t.Fatalf("unknown action: %d", w.Code)
	}
	if w := postAction(t, s, `{"Action":"make_global","ItemID":`+itoa(item)+`}`, map[string]string{"Origin": "https://evil.example"}); w.Code != 403 {
		t.Fatalf("cross origin: %d", w.Code)
	}
	if w := postAction(t, s, `{}`, map[string]string{"Content-Type": "text/plain"}); w.Code != 415 {
		t.Fatalf("content type: %d", w.Code)
	}
	if w := postAction(t, s, `{"Action":"make_global","ItemID":99999}`, nil); w.Code != 404 {
		t.Fatalf("unknown item: %d", w.Code)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func TestCapabilitiesAreServedAndCarriedByItemDetail(t *testing.T) {
	s, _, item, _ := envServer(t)
	for _, path := range []string{"/api/capabilities", "/api/items/" + itoa(item)} {
		r := httptest.NewRequest("GET", path, nil)
		r.Host = "127.0.0.1:7790"
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, r)
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"Setting":"skillOverrides"`) || !strings.Contains(rec.Body.String(), "Codex ignores skills.config") {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
		}
	}
}
