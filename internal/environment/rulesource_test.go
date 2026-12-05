package environment

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"appraisal/internal/api"
)

func (f *fixture) sourceState(itemID int64) string {
	f.t.Helper()
	item, err := f.c.ItemInfo(itemID)
	if err != nil {
		f.t.Fatal(err)
	}
	src, err := f.env.sourceStatus(item)
	if err != nil {
		f.t.Fatal(err)
	}
	return src.State
}

func TestSplitSectionLoc(t *testing.T) {
	for loc, want := range map[string][2]string{
		"/a/RULES.md#house-rules": {"/a/RULES.md", "house-rules"},
		"/a/RULES.md":             {"/a/RULES.md", ""},
		"/a#b/notes.md":           {"/a#b/notes.md", ""},
	} {
		if p, s := splitSectionLoc(loc); p != want[0] || s != want[1] {
			t.Errorf("%s -> %q %q", loc, p, s)
		}
	}
}

func TestSectionSourceStates(t *testing.T) {
	f := newFixture(t)
	path := f.ruleFile(".agents/RULES.md", fixtureRules)
	refs := f.ingestRules("RULES.md", path, "Claude", "Codex")
	house := refs["rule:RULES.md#house-rules"].ItemID
	f.ok(f.env.SetSource(api.ActionRequest{Action: api.ActionSetSource, ItemID: house, Path: path + "#house-rules"}))
	if got := f.sourceState(house); got != "same" {
		t.Fatalf("fresh=%s", got)
	}
	os.WriteFile(path, []byte(strings.Replace(fixtureRules, "Short subjects.", "Shorter subjects.", 1)), 0o644)
	if got := f.sourceState(house); got != "same" {
		t.Fatalf("other section edited=%s", got)
	}
	os.WriteFile(path, []byte(strings.Replace(fixtureRules, "Use tabs.", "Use spaces.", 1)), 0o644)
	if got := f.sourceState(house); got != "newer" {
		t.Fatalf("own section edited=%s", got)
	}
	os.WriteFile(path, []byte(fixtureRules), 0o644)
	if got := f.sourceState(house); got != "same" {
		t.Fatalf("restored=%s", got)
	}
	os.WriteFile(path, []byte(strings.Replace(fixtureRules, "# House rules", "# Home rules", 1)), 0o644)
	if got := f.sourceState(house); got != "missing" {
		t.Fatalf("renamed=%s", got)
	}
	os.Remove(path)
	if got := f.sourceState(house); got != "missing" {
		t.Fatalf("deleted=%s", got)
	}
	os.Mkdir(path, 0o755)
	if got := f.sourceState(house); got != "unreadable" {
		t.Fatalf("directory=%s", got)
	}
}

func TestWholeFileRuleSource(t *testing.T) {
	f := newFixture(t)
	path := f.ruleFile(".agents/runtime/codex.md", "# Codex notes\nRun the linter.\n")
	ref := f.ingestRules("runtime/codex.md", path, "Codex")["rule:runtime/codex.md"]
	f.ok(f.env.SetSource(api.ActionRequest{Action: api.ActionSetSource, ItemID: ref.ItemID, Path: path}))
	if got := f.sourceState(ref.ItemID); got != "same" {
		t.Fatalf("fresh=%s", got)
	}
	os.WriteFile(path, []byte("# Codex notes\nRun the tests.\n"), 0o644)
	if got := f.sourceState(ref.ItemID); got != "newer" {
		t.Fatalf("edited=%s", got)
	}
}

func TestSetSourceForRules(t *testing.T) {
	f := newFixture(t)
	path := f.ruleFile(".agents/RULES.md", fixtureRules)
	refs := f.ingestRules("RULES.md", path, "Claude", "Codex")
	house := refs["rule:RULES.md#house-rules"].ItemID
	runtime := f.ingestRules("runtime/codex.md", f.ruleFile(".agents/runtime/codex.md", "# Codex notes\n"), "Codex")["rule:runtime/codex.md"].ItemID
	claudeMd := f.ruleFile(".claude/CLAUDE.md", "# mine\n")
	refused := func(item int64, loc, want string) {
		t.Helper()
		res, err := f.env.SetSource(api.ActionRequest{Action: api.ActionSetSource, ItemID: item, Path: loc, DryRun: true})
		if err != nil && !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: err=%v", loc, err)
		}
		if err == nil && !strings.Contains(res.Refused, want) {
			t.Fatalf("%s: refused=%q want %q", loc, res.Refused, want)
		}
	}
	refused(house, "RULES.md#house-rules", "absolute")
	refused(house, path+"#nope", `no section "nope"`)
	refused(house, path, "name one section")
	refused(runtime, path+"#house-rules", "whole file")
	refused(house, claudeMd+"#mine", "the catalog writes")
	refused(house, filepath.Join(f.home, ".agents")+"#x", "not a file")
	refused(house, filepath.Join(f.home, "gone.md")+"#x", "missing")
	res := f.ok(f.env.SetSource(api.ActionRequest{Action: api.ActionSetSource, ItemID: house, Path: path + "#house-rules", DryRun: true}))
	if len(res.Changes) != 1 || res.Changes[0].Op != "set_source" || res.Changes[0].Path != path+"#house-rules" {
		t.Fatalf("changes=%+v", res.Changes)
	}
	if got, _ := f.c.ItemSource(house); got != "" {
		t.Fatalf("dry run stored %q", got)
	}
}
