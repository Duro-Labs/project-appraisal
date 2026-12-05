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

func TestRevertChangedAndMissingRule(t *testing.T) {
	f := newFixture(t)
	path := f.ruleFile(".agents/runtime/codex.md", "# Fixture note\nRun checks.\n")
	ref := f.ingestRules("runtime/codex.md", path, "Codex")["rule:runtime/codex.md"]
	target := filepath.Join(f.homes.Codex, "AGENTS.md")
	if err := os.WriteFile(target, []byte("# My notes\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.ok(f.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID, Tools: []string{"Codex"}}))
	want, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	req := api.ActionRequest{Action: api.ActionRevertDrift, ItemID: ref.ItemID, WorkspaceID: f.global}
	changed := strings.Replace(string(want), "Run checks.", "Skip checks.", 1)
	if err := os.WriteFile(target, []byte(changed), 0o600); err != nil {
		t.Fatal(err)
	}
	f.ok(f.env.RevertDrift(req))
	if got, err := os.ReadFile(target); err != nil || string(got) != string(want) {
		t.Fatalf("changed revert=%q err=%v", got, err)
	}
	if err := os.WriteFile(target, []byte("# My notes\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.ok(f.env.RevertDrift(req))
	if got, err := os.ReadFile(target); err != nil || string(got) != string(want) {
		t.Fatalf("missing revert=%q err=%v", got, err)
	}
}

func TestRevertUnreadableRuleRefused(t *testing.T) {
	f := newFixture(t)
	path := f.ruleFile(".agents/runtime/codex.md", "# Fixture note\n")
	ref := f.ingestRules("runtime/codex.md", path, "Codex")["rule:runtime/codex.md"]
	f.ok(f.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID, Tools: []string{"Codex"}}))
	target := filepath.Join(f.homes.Codex, "AGENTS.md")
	if err := os.WriteFile(target, []byte("<!-- appraisal:item x -->\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := f.env.RevertDrift(api.ActionRequest{Action: api.ActionRevertDrift, ItemID: ref.ItemID, WorkspaceID: f.global})
	if err != nil || res.Refused == "" {
		t.Fatalf("result=%+v err=%v", res, err)
	}
}

func TestAdoptChangedRuleSavesVersion(t *testing.T) {
	f := newFixture(t)
	source := f.ruleFile(".agents/runtime/codex.md", "# Fixture note\nRun checks.\n")
	ref := f.ingestRules("runtime/codex.md", source, "Codex")["rule:runtime/codex.md"]
	f.ok(f.env.SetSource(api.ActionRequest{Action: api.ActionSetSource, ItemID: ref.ItemID, Path: source}))
	f.ok(f.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID, Tools: []string{"Codex"}}))
	target := filepath.Join(f.homes.Codex, "AGENTS.md")
	before, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte(strings.Replace(string(before), "Run checks.", "Run extra checks.", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	res := f.ok(f.env.AdoptDrift(api.ActionRequest{Action: api.ActionAdoptDrift, ItemID: ref.ItemID, WorkspaceID: f.global}))
	if len(res.Warnings) == 0 {
		t.Fatal("missing source warning")
	}
	p, err := f.c.Placement(ref.ItemID, f.global)
	if err != nil {
		t.Fatal(err)
	}
	if p.VersionID == ref.VersionID {
		t.Fatal("placement still uses old version")
	}
	files, err := f.c.VersionFiles(p.VersionID)
	if err != nil || len(files) != 1 || string(files[0].Content) != "# Fixture note\nRun extra checks.\n" {
		t.Fatalf("files=%+v err=%v", files, err)
	}
	if drift, err := f.env.Drift(p.ID); err != nil || len(drift) != 0 {
		t.Fatalf("drift=%+v err=%v", drift, err)
	}
}

func TestAdoptMissingRuleMakesPlacementInactive(t *testing.T) {
	f := newFixture(t)
	source := f.ruleFile(".agents/runtime/codex.md", "# Fixture note\n")
	ref := f.ingestRules("runtime/codex.md", source, "Codex")["rule:runtime/codex.md"]
	f.ok(f.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID, Tools: []string{"Codex"}}))
	target := filepath.Join(f.homes.Codex, "AGENTS.md")
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	f.ok(f.env.AdoptDrift(api.ActionRequest{Action: api.ActionAdoptDrift, ItemID: ref.ItemID, WorkspaceID: f.global}))
	p, err := f.c.Placement(ref.ItemID, f.global)
	if err != nil {
		t.Fatal(err)
	}
	if p.State != "inactive" {
		t.Fatalf("placement=%+v", p)
	}
	rows, err := f.c.RuleBlocks(p.ID)
	if err != nil || len(rows) != 1 || rows[0].Active {
		t.Fatalf("rows=%+v err=%v", rows, err)
	}
}

func TestAdoptMissingProjectRuleRemovesIgnore(t *testing.T) {
	f := newFixture(t)
	repo, _ := repoWithWorktree(t)
	ws := f.project(repo)
	source := f.ruleFile(".agents/runtime/codex.md", "# Fixture note\n")
	ref := f.ingestRules("runtime/codex.md", source, "Codex")["rule:runtime/codex.md"]
	f.ok(f.env.Activate(api.ActionRequest{Action: api.ActionAddToProject, ItemID: ref.ItemID, WorkspaceID: ws, Tools: []string{"Codex"}}))
	if err := os.Remove(filepath.Join(repo, "AGENTS.md")); err != nil {
		t.Fatal(err)
	}
	f.ok(f.env.AdoptDrift(api.ActionRequest{Action: api.ActionAdoptDrift, ItemID: ref.ItemID, WorkspaceID: ws}))
	p, err := f.c.Placement(ref.ItemID, ws)
	if err != nil {
		t.Fatal(err)
	}
	if p.State != "inactive" {
		t.Fatalf("placement=%+v", p)
	}
	ex, err := f.c.Excludes(p.ID)
	if err != nil || len(ex) != 0 {
		t.Fatalf("excludes=%+v err=%v", ex, err)
	}
	if body, _ := os.ReadFile(filepath.Join(repo, ".git", "info", "exclude")); strings.Contains(string(body), "/AGENTS.md") {
		t.Fatalf("AGENTS.md remains in the git exclude block:\n%s", body)
	}
}
