package environment

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"appraisal/internal/api"
)

func TestRuleDriftStatuses(t *testing.T) {
	for name, edit := range map[string]struct {
		change func(*testing.T, string)
		want   string
	}{
		"fresh": {change: func(*testing.T, string) {}, want: ""},
		"outside": {change: func(t *testing.T, path string) {
			t.Helper()
			file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := file.WriteString("Hand note.\n"); err != nil {
				t.Fatal(err)
			}
			file.Close()
		}, want: ""},
		"changed": {change: func(t *testing.T, path string) {
			t.Helper()
			body, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			body = []byte(strings.Replace(string(body), "Run checks.", "Skip checks.", 1))
			if err := os.WriteFile(path, body, 0o600); err != nil {
				t.Fatal(err)
			}
		}, want: "changed"},
		"missing block": {change: func(t *testing.T, path string) {
			t.Helper()
			if err := os.WriteFile(path, []byte("# My notes\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, want: "missing"},
		"malformed": {change: func(t *testing.T, path string) {
			t.Helper()
			if err := os.WriteFile(path, []byte("<!-- appraisal:item x -->\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, want: "unreadable"},
		"linked": {change: func(t *testing.T, path string) {
			t.Helper()
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(filepath.Dir(path), "elsewhere.md"), path); err != nil {
				t.Fatal(err)
			}
		}, want: "unreadable"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			path := f.ruleFile(".agents/runtime/codex.md", "# Fixture note\nRun checks.\n")
			ref := f.ingestRules("runtime/codex.md", path, "Codex")["rule:runtime/codex.md"]
			target := filepath.Join(f.homes.Codex, "AGENTS.md")
			if err := os.WriteFile(target, []byte("# My notes\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			f.ok(f.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID, Tools: []string{"Codex"}}))
			p, err := f.c.Placement(ref.ItemID, f.global)
			if err != nil {
				t.Fatal(err)
			}
			edit.change(t, target)
			drift, err := f.env.Drift(p.ID)
			if err != nil {
				t.Fatal(err)
			}
			if edit.want == "" {
				if len(drift) != 0 {
					t.Fatalf("drift=%+v", drift)
				}
			} else if len(drift) != 1 || drift[0].Path != target || drift[0].Status != edit.want {
				t.Fatalf("drift=%+v, want %s", drift, edit.want)
			}
		})
	}
}
