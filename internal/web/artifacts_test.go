package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"appraisal/internal/artifact"
	"appraisal/internal/store"
)

func TestArtifactReadEditConflictAndDelete(t *testing.T) {
	root := t.TempDir()
	shared := filepath.Join(root, "agents")
	if err := os.MkdirAll(shared, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(shared, "RULES.md")
	if err := os.WriteFile(path, []byte("before"), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(root, "appraisal.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	h := (&Server{Store: st, Artifacts: artifact.Config{SharedHome: shared}}).Handler()
	w := do(t, h, httptest.NewRequest("GET", "/api/artifacts", nil))
	var listed struct{ Items []artifact.Item }
	if err := json.Unmarshal(w.Body.Bytes(), &listed); err != nil || w.Code != 200 || len(listed.Items) != 1 {
		t.Fatalf("list: %d %+v, %v", w.Code, listed, err)
	}
	item := listed.Items[0]
	w = do(t, h, httptest.NewRequest("GET", "/api/artifact?id="+item.ID, nil))
	var opened struct {
		Item    artifact.Item
		Content string
	}
	if err := json.Unmarshal(w.Body.Bytes(), &opened); err != nil || opened.Content != "before" {
		t.Fatalf("read: %d %+v, %v", w.Code, opened, err)
	}
	w = do(t, h, artifactRequest("PUT", map[string]string{"ID": item.ID, "Hash": item.Hash, "Content": "after"}))
	if err := json.Unmarshal(w.Body.Bytes(), &opened); err != nil || w.Code != 200 || opened.Content != "after" {
		t.Fatalf("save: %d %+v, %v", w.Code, opened, err)
	}
	w = do(t, h, artifactRequest("DELETE", map[string]string{"ID": item.ID, "Hash": item.Hash}))
	if w.Code != 409 {
		t.Fatalf("stale delete: %d", w.Code)
	}
	w = do(t, h, artifactRequest("DELETE", map[string]string{"ID": item.ID, "Hash": opened.Item.Hash}))
	if w.Code != 200 {
		t.Fatalf("delete: %d %s", w.Code, w.Body.String())
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("file still exists: %v", err)
	}
	if w := do(t, h, httptest.NewRequest("GET", "/api/artifact?id=../../etc/passwd", nil)); w.Code != 404 {
		t.Fatalf("arbitrary path: %d", w.Code)
	}
}

func TestArtifactMutationsRejectInvalidConfigAndForeignOrigin(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "hooks.json")
	if err := os.WriteFile(path, []byte(`{"hooks":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(root, "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	h := (&Server{Store: st, Artifacts: artifact.Config{CodexHome: root}}).Handler()
	var listed struct{ Items []artifact.Item }
	w := do(t, h, httptest.NewRequest("GET", "/api/artifacts", nil))
	if err := json.Unmarshal(w.Body.Bytes(), &listed); err != nil || len(listed.Items) != 1 {
		t.Fatalf("list = %+v, %v", listed, err)
	}
	item := listed.Items[0]
	request := artifactRequest("PUT", map[string]string{"ID": item.ID, "Hash": item.Hash, "Content": "{"})
	if w := do(t, h, request); w.Code != 400 {
		t.Fatalf("invalid JSON: %d", w.Code)
	}
	request = artifactRequest("PUT", map[string]string{"ID": item.ID, "Hash": item.Hash, "Content": `{"hooks":[]}`})
	request.Header.Set("Origin", "https://evil.example")
	if w := do(t, h, request); w.Code != 403 {
		t.Fatalf("foreign origin: %d", w.Code)
	}
	if w := do(t, h, artifactRequest("DELETE", map[string]string{"ID": item.ID, "Hash": item.Hash})); w.Code != 403 {
		t.Fatalf("hook config deletion: %d", w.Code)
	}
}

func artifactRequest(method string, body any) *http.Request {
	data, _ := json.Marshal(body)
	r := httptest.NewRequest(method, "/api/artifact", bytes.NewReader(data))
	r.Host = "127.0.0.1:7790"
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", "http://127.0.0.1:7790")
	return r
}

func TestFolderFromPathFilterCanBeOpenedAndSaved(t *testing.T) {
	root := t.TempDir()
	folder := filepath.Join(root, "blank-slate-test")
	settings := filepath.Join(folder, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settings), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, []byte(`{"disableAllHooks": true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(root, "appraisal.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	h := (&Server{Store: st}).Handler()
	w := do(t, h, httptest.NewRequest("GET", "/api/artifacts?q="+folder, nil))
	var listed struct{ Items []artifact.Item }
	if err := json.Unmarshal(w.Body.Bytes(), &listed); err != nil || len(listed.Items) != 1 {
		t.Fatalf("list: %s, %v", w.Body.String(), err)
	}
	item := listed.Items[0]
	if w := do(t, h, httptest.NewRequest("GET", "/api/artifact?id="+item.ID+"&q="+folder, nil)); w.Code != 200 {
		t.Fatalf("open with the filter that listed it: %d %s", w.Code, w.Body.String())
	}
	body, _ := json.Marshal(map[string]string{"ID": item.ID, "Hash": item.Hash, "Content": `{"disableAllHooks": false}`, "Query": folder})
	req := httptest.NewRequest("PUT", "/api/artifact", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if w := do(t, h, req); w.Code != 200 {
		t.Fatalf("save: %d %s", w.Code, w.Body.String())
	}
	if got, _ := os.ReadFile(settings); string(got) != `{"disableAllHooks": false}` {
		t.Fatalf("saved content = %s", got)
	}
}

func TestArtifactListCollapsesWorktreeCopiesUnlessAsked(t *testing.T) {
	root := t.TempDir()
	main, wt := filepath.Join(root, "repo"), filepath.Join(root, "wt")
	gitdir := filepath.Join(main, ".git", "worktrees", "wt")
	for path, body := range map[string]string{
		filepath.Join(gitdir, "commondir"):                        "../..",
		filepath.Join(wt, ".git"):                                 "gitdir: " + gitdir,
		filepath.Join(main, ".claude", "skills", "a", "SKILL.md"): "a",
		filepath.Join(wt, ".claude", "skills", "a", "SKILL.md"):   "a",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	st, err := store.Open(filepath.Join(root, "appraisal.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	h := (&Server{Store: st, Artifacts: artifact.Config{Workspaces: []string{main, wt}}}).Handler()
	for url, want := range map[string]int{"/api/artifacts": 1, "/api/artifacts?copies=1": 2} {
		var listed struct{ Items []artifact.Item }
		w := do(t, h, httptest.NewRequest("GET", url, nil))
		if err := json.Unmarshal(w.Body.Bytes(), &listed); err != nil || len(listed.Items) != want {
			t.Fatalf("%s: %d items, want %d (%v)", url, len(listed.Items), want, err)
		}
	}
}
