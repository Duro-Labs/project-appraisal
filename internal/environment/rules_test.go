package environment

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"appraisal/internal/api"
)

func TestMakeRuleGlobalCodexWritesBlock(t *testing.T) {
	f := newFixture(t)
	path := f.ruleFile(".agents/runtime/codex.md", "# Fixture note\nRun checks.\n")
	ref := f.ingestRules("runtime/codex.md", path, "Codex")["rule:runtime/codex.md"]
	target := filepath.Join(f.homes.Codex, "AGENTS.md")
	if err := os.WriteFile(target, []byte("# My notes\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dry := f.ok(f.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID, Tools: []string{"Codex"}, DryRun: true}))
	if len(dry.Changes) != 1 || dry.Changes[0].Op != "config" || dry.Changes[0].Path != target {
		t.Fatalf("dry run changes=%+v", dry.Changes)
	}
	f.ok(f.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID, Tools: []string{"Codex"}}))
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"# My notes\n", "<!-- appraisal:item rule:runtime/codex.md -->", "# Fixture note\nRun checks.\n", "<!-- /appraisal:item -->"} {
		if !strings.Contains(string(got), text) {
			t.Fatalf("target lacks %q: %q", text, got)
		}
	}
	info, err := os.Stat(target)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode=%v err=%v", info, err)
	}
	p, err := f.c.Placement(ref.ItemID, f.global)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := f.c.RuleBlocks(p.ID)
	if err != nil || len(rows) != 1 || rows[0].Target != target || !rows[0].Active {
		t.Fatalf("blocks=%+v err=%v", rows, err)
	}
	f.ok(f.env.Deactivate(api.ActionRequest{Action: api.ActionDeactivate, ItemID: ref.ItemID, WorkspaceID: f.global}))
	if after, err := os.ReadFile(target); err != nil || string(after) != "# My notes\n" {
		t.Fatalf("after deactivate=%q err=%v", after, err)
	}
	f.ok(f.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID, Tools: []string{"Codex"}}))
	if after, err := os.ReadFile(target); err != nil || string(after) != string(got) {
		t.Fatalf("after reactivate=%q err=%v", after, err)
	}
}

func TestRuleRoundTripKeepsMissingFinalNewline(t *testing.T) {
	f := newFixture(t)
	path := f.ruleFile(".agents/runtime/codex.md", "# Fixture note\nRun checks.\n")
	ref := f.ingestRules("runtime/codex.md", path, "Codex")["rule:runtime/codex.md"]
	target := filepath.Join(f.homes.Codex, "AGENTS.md")
	before := []byte("# My notes")
	if err := os.WriteFile(target, before, 0o600); err != nil {
		t.Fatal(err)
	}
	f.ok(f.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID, Tools: []string{"Codex"}}))
	f.ok(f.env.Deactivate(api.ActionRequest{Action: api.ActionDeactivate, ItemID: ref.ItemID, WorkspaceID: f.global}))
	if after, err := os.ReadFile(target); err != nil || string(after) != string(before) {
		t.Fatalf("after deactivate=%q err=%v", after, err)
	}
}

func TestRuleRefusesMalformedOrLinkedTarget(t *testing.T) {
	for name, setup := range map[string]func(*testing.T, string){
		"malformed": func(t *testing.T, target string) {
			t.Helper()
			if err := os.WriteFile(target, []byte("<!-- appraisal:item x -->\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		},
		"linked": func(t *testing.T, target string) {
			t.Helper()
			if err := os.Symlink(filepath.Join(filepath.Dir(target), "other.md"), target); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			path := f.ruleFile(".agents/runtime/codex.md", "# Fixture note\n")
			ref := f.ingestRules("runtime/codex.md", path, "Codex")["rule:runtime/codex.md"]
			target := filepath.Join(f.homes.Codex, "AGENTS.md")
			setup(t, target)
			res, err := f.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID, Tools: []string{"Codex"}})
			if err != nil || res.Refused == "" {
				t.Fatalf("result=%+v err=%v", res, err)
			}
		})
	}
}

func TestSecondSectionLandsInSourceOrder(t *testing.T) {
	f := newFixture(t)
	path := f.ruleFile(".agents/RULES.md", fixtureRules)
	refs := f.ingestRules("RULES.md", path, "Codex")
	first := refs["rule:RULES.md#house-rules"]
	second := refs["rule:RULES.md#commit-style"]
	f.ok(f.env.SetSource(api.ActionRequest{Action: api.ActionSetSource, ItemID: first.ItemID, Path: path + "#house-rules"}))
	f.ok(f.env.SetSource(api.ActionRequest{Action: api.ActionSetSource, ItemID: second.ItemID, Path: path + "#commit-style"}))
	f.ok(f.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: second.ItemID, Tools: []string{"Codex"}}))
	f.ok(f.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: first.ItemID, Tools: []string{"Codex"}}))
	target := filepath.Join(f.homes.Codex, "AGENTS.md")
	body, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	a, b := strings.Index(string(body), "# House rules"), strings.Index(string(body), "# Commit style")
	if a < 0 || b < 0 || a >= b {
		t.Fatalf("sections out of order: %q", body)
	}
}
