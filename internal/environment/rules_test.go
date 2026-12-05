package environment

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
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

func TestProjectRuleWritesEveryWorktree(t *testing.T) {
	f := newFixture(t)
	repo, worktree := repoWithWorktree(t)
	ws := f.project(repo, worktree)
	path := f.ruleFile(".agents/runtime/codex.md", "# Fixture note\nRun checks.\n")
	ref := f.ingestRules("runtime/codex.md", path, "Codex")["rule:runtime/codex.md"]
	f.ok(f.env.Activate(api.ActionRequest{Action: api.ActionAddToProject, ItemID: ref.ItemID, WorkspaceID: ws, Tools: []string{"Codex"}}))
	for _, dir := range []string{repo, worktree} {
		body, err := os.ReadFile(filepath.Join(dir, "AGENTS.md"))
		if err != nil || !strings.Contains(string(body), "<!-- appraisal:item rule:runtime/codex.md -->") {
			t.Fatalf("%s AGENTS.md=%q err=%v", dir, body, err)
		}
		if status := git(t, dir, "status", "--porcelain"); status != "" {
			t.Fatalf("%s not ignored: %s", dir, status)
		}
	}
	f.ok(f.env.Deactivate(api.ActionRequest{Action: api.ActionDeactivate, ItemID: ref.ItemID, WorkspaceID: ws}))
	for _, dir := range []string{repo, worktree} {
		if _, err := os.Stat(filepath.Join(dir, "AGENTS.md")); !os.IsNotExist(err) {
			t.Fatalf("%s AGENTS.md remains: %v", dir, err)
		}
	}
}

func TestProjectRuleRefusesTrackedTarget(t *testing.T) {
	f := newFixture(t)
	repo, _ := repoWithWorktree(t)
	ws := f.project(repo)
	target := filepath.Join(repo, "AGENTS.md")
	if err := os.WriteFile(target, []byte("# Tracked notes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "add", "AGENTS.md")
	path := f.ruleFile(".agents/runtime/codex.md", "# Fixture note\n")
	ref := f.ingestRules("runtime/codex.md", path, "Codex")["rule:runtime/codex.md"]
	res, err := f.env.Activate(api.ActionRequest{Action: api.ActionAddToProject, ItemID: ref.ItemID, WorkspaceID: ws, Tools: []string{"Codex"}})
	if err != nil || !strings.Contains(res.Refused, "tracked") {
		t.Fatalf("result=%+v err=%v", res, err)
	}
	if body, err := os.ReadFile(target); err != nil || string(body) != "# Tracked notes\n" {
		t.Fatalf("target=%q err=%v", body, err)
	}
}

func TestProjectRuleLeavesHandEditsOutsideBlock(t *testing.T) {
	f := newFixture(t)
	repo, _ := repoWithWorktree(t)
	ws := f.project(repo)
	target := filepath.Join(repo, "AGENTS.md")
	if err := os.WriteFile(target, []byte("# My notes\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := f.ruleFile(".agents/runtime/codex.md", "# Fixture note\n")
	ref := f.ingestRules("runtime/codex.md", path, "Codex")["rule:runtime/codex.md"]
	f.ok(f.env.Activate(api.ActionRequest{Action: api.ActionAddToProject, ItemID: ref.ItemID, WorkspaceID: ws, Tools: []string{"Codex"}}))
	file, err := os.OpenFile(target, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString("Hand edit.\n"); err != nil {
		t.Fatal(err)
	}
	file.Close()
	f.ok(f.env.Deactivate(api.ActionRequest{Action: api.ActionDeactivate, ItemID: ref.ItemID, WorkspaceID: ws}))
	if body, err := os.ReadFile(target); err != nil || string(body) != "# My notes\nHand edit.\n" {
		t.Fatalf("target=%q err=%v", body, err)
	}
	if info, err := os.Stat(target); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode=%v err=%v", info, err)
	}
}

func TestTwoProjectRulesShareOneTarget(t *testing.T) {
	f := newFixture(t)
	repo, _ := repoWithWorktree(t)
	ws := f.project(repo)
	a := f.ruleFile(".agents/runtime/codex.md", "# First\n")
	b := f.ruleFile(".agents/runtime/extra.md", "# Second\n")
	first := f.ingestRules("runtime/codex.md", a, "Codex")["rule:runtime/codex.md"]
	second := f.ingestRules("runtime/extra.md", b, "Codex")["rule:runtime/extra.md"]
	for _, ref := range []int64{first.ItemID, second.ItemID} {
		f.ok(f.env.Activate(api.ActionRequest{Action: api.ActionAddToProject, ItemID: ref, WorkspaceID: ws, Tools: []string{"Codex"}}))
	}
	f.ok(f.env.Deactivate(api.ActionRequest{Action: api.ActionDeactivate, ItemID: first.ItemID, WorkspaceID: ws}))
	target := filepath.Join(repo, "AGENTS.md")
	if body, err := os.ReadFile(target); err != nil || !strings.Contains(string(body), "# Second") || strings.Contains(string(body), "# First") {
		t.Fatalf("after first deactivation=%q err=%v", body, err)
	}
	if status := git(t, repo, "status", "--porcelain"); status != "" {
		t.Fatalf("target no longer ignored: %s", status)
	}
	f.ok(f.env.Deactivate(api.ActionRequest{Action: api.ActionDeactivate, ItemID: second.ItemID, WorkspaceID: ws}))
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("target remains: %v", err)
	}
}

func TestProjectRuleUsesClaudeAndCodexTargets(t *testing.T) {
	f := newFixture(t)
	repo, worktree := repoWithWorktree(t)
	ws := f.project(repo, worktree)
	path := f.ruleFile(".agents/RULES.md", fixtureRules)
	ref := f.ingestRules("RULES.md", path, "Claude", "Codex")["rule:RULES.md#house-rules"]
	f.ok(f.env.Activate(api.ActionRequest{Action: api.ActionAddToProject, ItemID: ref.ItemID, WorkspaceID: ws, Tools: []string{"Claude", "Codex"}}))
	for _, dir := range []string{repo, worktree} {
		for _, name := range []string{"CLAUDE.md", "AGENTS.md"} {
			body, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil || !strings.Contains(string(body), "# House rules") {
				t.Fatalf("%s/%s=%q err=%v", dir, name, body, err)
			}
		}
	}
	f.ok(f.env.Deactivate(api.ActionRequest{Action: api.ActionDeactivate, ItemID: ref.ItemID, WorkspaceID: ws}))
	for _, dir := range []string{repo, worktree} {
		for _, name := range []string{"CLAUDE.md", "AGENTS.md"} {
			if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
				t.Fatalf("%s/%s remains: %v", dir, name, err)
			}
		}
	}
}

func TestProjectCodexAndCursorShareOneBlock(t *testing.T) {
	f := newFixture(t)
	repo, _ := repoWithWorktree(t)
	ws := f.project(repo)
	path := f.ruleFile(".agents/runtime/codex.md", "# Shared note\n")
	ref := f.ingestRules("runtime/codex.md", path, "Codex", "Cursor")["rule:runtime/codex.md"]
	f.ok(f.env.Activate(api.ActionRequest{Action: api.ActionAddToProject, ItemID: ref.ItemID, WorkspaceID: ws, Tools: []string{"Codex", "Cursor"}}))
	body, err := os.ReadFile(filepath.Join(repo, "AGENTS.md"))
	if err != nil || strings.Count(string(body), "<!-- appraisal:item ") != 1 {
		t.Fatalf("target=%q err=%v", body, err)
	}
	p, _ := f.c.Placement(ref.ItemID, ws)
	rows, err := f.c.RuleBlocks(p.ID)
	if err != nil || len(rows) != 1 || !slices.Equal(rows[0].Tools, []string{"Codex", "Cursor"}) {
		t.Fatalf("rows=%+v err=%v", rows, err)
	}
}

func TestProjectRuleApplyFailureRestoresBothTargets(t *testing.T) {
	f := newFixture(t)
	repo, _ := repoWithWorktree(t)
	ws := f.project(repo)
	path := f.ruleFile(".agents/RULES.md", fixtureRules)
	ref := f.ingestRules("RULES.md", path, "Claude", "Codex")["rule:RULES.md#house-rules"]
	f.env.opHook = func(_ int, operation op) error {
		if operation.Kind == "config" && strings.HasSuffix(operation.Path, "CLAUDE.md") {
			return errors.New("fixture disk failure")
		}
		return nil
	}
	if _, err := f.env.Activate(api.ActionRequest{Action: api.ActionAddToProject, ItemID: ref.ItemID, WorkspaceID: ws, Tools: []string{"Claude", "Codex"}}); err == nil {
		t.Fatal("expected apply failure")
	}
	for _, name := range []string{"AGENTS.md", "CLAUDE.md"} {
		if _, err := os.Stat(filepath.Join(repo, name)); !os.IsNotExist(err) {
			t.Fatalf("%s remains: %v", name, err)
		}
	}
	if _, err := f.c.Placement(ref.ItemID, ws); err == nil {
		t.Fatal("placement saved after failed apply")
	}
}

func TestMdcRuleProjectsAsFile(t *testing.T) {
	f := newFixture(t)
	repo, _ := repoWithWorktree(t)
	ws := f.project(repo)
	path := f.ruleFile(".agents/typing.mdc", "---\ndescription: Fixture typing\n---\nUse strict mode.\n")
	ref := f.ingestRules("typing.mdc", path, "Cursor")["rule:typing.mdc"]
	f.ok(f.env.Activate(api.ActionRequest{Action: api.ActionAddToProject, ItemID: ref.ItemID, WorkspaceID: ws, Tools: []string{"Cursor"}}))
	target := filepath.Join(repo, ".cursor", "rules", "typing.mdc")
	if body, err := os.ReadFile(target); err != nil || string(body) != "---\ndescription: Fixture typing\n---\nUse strict mode.\n" {
		t.Fatalf("target=%q err=%v", body, err)
	}
	if status := git(t, repo, "status", "--porcelain"); status != "" {
		t.Fatalf("target not ignored: %s", status)
	}
	p, err := f.c.Placement(ref.ItemID, ws)
	if err != nil {
		t.Fatal(err)
	}
	if drift, err := f.env.Drift(p.ID); err != nil || len(drift) != 0 {
		t.Fatalf("drift=%+v err=%v", drift, err)
	}
	f.ok(f.env.Deactivate(api.ActionRequest{Action: api.ActionDeactivate, ItemID: ref.ItemID, WorkspaceID: ws}))
	if _, err := os.Stat(filepath.Join(repo, ".cursor")); !os.IsNotExist(err) {
		t.Fatalf("created cursor folder remains: %v", err)
	}
}

func TestMakeRuleGlobalForClaudeAndCodex(t *testing.T) {
	f := newFixture(t)
	path := f.ruleFile(".agents/RULES.md", fixtureRules)
	refs := f.ingestRules("RULES.md", path, "Claude", "Codex")
	var key string
	for k := range refs {
		if strings.Contains(k, "commit") {
			key = k
		}
	}
	ref := refs[key]
	agents := filepath.Join(f.homes.Codex, "AGENTS.md")
	if err := os.WriteFile(agents, []byte("# My notes\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	claude := filepath.Join(f.homes.Claude, "rules", "rules-commit-style.md")
	dry := f.ok(f.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID, Tools: []string{"Claude", "Codex"}, DryRun: true}))
	var paths []string
	for _, c := range dry.Changes {
		paths = append(paths, c.Op+" "+c.Path)
	}
	want := []string{"config " + agents, "mkdir " + filepath.Dir(claude), "config " + claude}
	slices.Sort(paths)
	slices.Sort(want)
	if !slices.Equal(paths, want) {
		t.Fatalf("changes %v, want %v", paths, want)
	}
	f.ok(f.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID, Tools: []string{"Claude", "Codex"}}))
	body, err := os.ReadFile(claude)
	if err != nil || !strings.HasPrefix(string(body), "<!-- appraisal:item "+key+" -->") || !strings.Contains(string(body), "Short subjects.") {
		t.Fatalf("claude rule file %q err=%v", body, err)
	}
	p, _ := f.c.Placement(ref.ItemID, f.global)
	if d, err := f.env.Drift(p.ID); err != nil || len(d) != 0 {
		t.Fatalf("drift %+v %v", d, err)
	}
	f.ok(f.env.Deactivate(api.ActionRequest{Action: api.ActionDeactivate, ItemID: ref.ItemID, WorkspaceID: f.global}))
	if _, err := os.Lstat(claude); !os.IsNotExist(err) {
		t.Fatalf("claude rule file left behind: %v", err)
	}
	if after, _ := os.ReadFile(agents); string(after) != "# My notes\n" {
		t.Fatalf("AGENTS.md after deactivate %q", after)
	}
}
