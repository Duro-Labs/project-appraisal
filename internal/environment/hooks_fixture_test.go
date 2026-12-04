package environment

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"appraisal/internal/api"
	"appraisal/internal/catalog"
)

type hookHome struct {
	*fixture
	repo, scripts, settings, codex, cursor string
}

func newHookHome(t *testing.T) *hookHome {
	t.Helper()
	f := newFixture(t)
	t.Setenv("HOME", f.home)
	repo := filepath.Join(t.TempDir(), "profiles")
	if err := os.MkdirAll(filepath.Join(repo, "hooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	scripts := filepath.Join(f.homes.Agents, "hooks")
	if err := os.Symlink(filepath.Join(repo, "hooks"), scripts); err != nil {
		t.Fatal(err)
	}
	return &hookHome{fixture: f, repo: repo, scripts: scripts,
		settings: filepath.Join(f.homes.Claude, "settings.json"),
		codex:    filepath.Join(f.homes.Codex, "hooks.json"),
		cursor:   filepath.Join(f.homes.Cursor, "hooks.json")}
}

func (h *hookHome) script(name, body string) string {
	h.t.Helper()
	mustWrite(h.t, filepath.Join(h.repo, "hooks", name), body, 0o755)
	return filepath.Join(h.scripts, name)
}

func (h *hookHome) hookItem(name, body string) catalog.Ref {
	h.t.Helper()
	ref, err := h.c.PutVersion(catalog.NewVersion{Key: "hook:" + name, Kind: "hook", Name: name, Tools: []string{"Claude", "Codex"},
		Files: []catalog.File{{Path: name, Mode: 0o755, Content: []byte(body)}}, Origin: catalog.Origin{SourceID: h.src, Path: "/fixture/" + name}})
	if err != nil {
		h.t.Fatal(err)
	}
	return ref
}

func (h *hookHome) item(key string) int64 {
	h.t.Helper()
	var id int64
	if err := h.c.DB().QueryRow(`SELECT id FROM catalog_items WHERE key=?`, key).Scan(&id); err != nil {
		h.t.Fatalf("item %s: %v", key, err)
	}
	return id
}

func (h *hookHome) setSource(item int64, path string) {
	h.t.Helper()
	h.ok(h.env.SetSource(api.ActionRequest{Action: api.ActionSetSource, ItemID: item, Path: path}))
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func hookBody(name string) string { return fmt.Sprintf("#!/bin/sh\n# %s\nexit 0\n", name) }

const claudeHead = `{
  "permissions": {
    "allow": []
  },
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "Bash",
        "hooks": [
          {
            "type": "command",
            "command": "%s",
            "timeout": 10
          }
        ]
      }
    ]`

const claudeSessionStart = `,
    "SessionStart": [
      {
        "matcher": "*",
        "hooks": [
          {
            "type": "command",
            "command": "%s"
          }
        ]
      }
    ]`

const claudeTail = `
  },
  "theme": "dark"
}
`

func claudeSettings(guard string, sessionStart ...string) string {
	s := fmt.Sprintf(claudeHead, guard)
	for _, c := range sessionStart {
		s += fmt.Sprintf(claudeSessionStart, c)
	}
	return s + claudeTail
}

func codexHooks(commands ...string) string {
	var entries []string
	for _, c := range commands {
		entries = append(entries, fmt.Sprintf("          {\n            \"type\": \"command\",\n            \"command\": \"%s\",\n            \"timeout\": 10\n          }", c))
	}
	return "{\n  \"description\": \"fixture guards\",\n  \"hooks\": {\n    \"PreToolUse\": [\n      {\n        \"matcher\": \"Bash\",\n        \"hooks\": [\n" +
		strings.Join(entries, ",\n") + "\n        ]\n      }\n    ]\n  }\n}\n"
}
