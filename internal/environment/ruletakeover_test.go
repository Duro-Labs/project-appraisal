package environment

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"appraisal/internal/api"
)

const takeoverRules = "<!-- fixture preamble -->\n\n# House rules\nUse tabs.\n\n# Commit style\nShort subjects.\n"

type ruleHome struct {
	*fixture
	claudeMd, agentsMd string
}

func newRuleHome(t *testing.T) *ruleHome {
	f := newFixture(t)
	h := &ruleHome{fixture: f, claudeMd: filepath.Join(f.homes.Claude, "CLAUDE.md"), agentsMd: filepath.Join(f.homes.Codex, "AGENTS.md")}
	rules := f.ruleFile(".agents/RULES.md", takeoverRules)
	claude := f.ruleFile(".agents/runtime/claude.md", "# Claude notes\nClaude only.\n")
	codex := f.ruleFile(".agents/runtime/codex.md", "# Codex notes\nCodex only.\n")
	f.ingestRules("RULES.md", rules, "Claude", "Codex")
	f.ingestRules("runtime/claude.md", claude, "Claude")
	f.ingestRules("runtime/codex.md", codex, "Codex")
	mustWrite(t, h.claudeMd, "@~/.agents/RULES.md\n@~/.agents/runtime/claude.md\n", 0o644)
	body := strings.SplitN(takeoverRules, "\n", 2)[1]
	mustWrite(t, h.agentsMd, generatedHeader+" from fixtures. -->\n\n"+body+"\n# Codex notes\nCodex only.\n", 0o600)
	return h
}

func stripMarkers(s string) string {
	var out []string
	for _, line := range strings.SplitAfter(s, "\n") {
		if !strings.HasPrefix(line, "<!-- appraisal:item") && !strings.HasPrefix(line, "<!-- /appraisal:item") {
			out = append(out, line)
		}
	}
	return strings.Join(out, "")
}

func TestTakeOverRulesReplacesGeneratorOutput(t *testing.T) {
	h := newRuleHome(t)
	before := read(t, h.agentsMd)
	dry := h.ok(h.env.TakeOver(api.ActionRequest{Action: api.ActionTakeOver, WorkspaceID: h.global, Kind: "rule", DryRun: true}))
	claims := 0
	for _, c := range dry.Changes {
		if c.Op == "claim_block" {
			claims++
		}
	}
	if claims != 4 || read(t, h.agentsMd) != before {
		t.Fatalf("dry run changes %+v", dry.Changes)
	}
	h.ok(h.env.TakeOver(api.ActionRequest{Action: api.ActionTakeOver, WorkspaceID: h.global, Kind: "rule"}))
	if got := stripMarkers(read(t, h.agentsMd)); got != "# House rules\nUse tabs.\n\n# Commit style\nShort subjects.\n# Codex notes\nCodex only.\n" {
		t.Fatalf("AGENTS.md text:\n%s", got)
	}
	if info, _ := os.Stat(h.agentsMd); info.Mode().Perm() != 0o600 {
		t.Fatalf("AGENTS.md mode %v", info.Mode())
	}
	if read(t, h.claudeMd) != "" {
		t.Fatalf("CLAUDE.md kept: %q", read(t, h.claudeMd))
	}
	rules := filepath.Join(h.homes.Claude, "rules")
	for name, text := range map[string]string{"rules-house-rules.md": "Use tabs.", "rules-commit-style.md": "Short subjects.", "runtime-claude.md": "Claude only."} {
		if !strings.Contains(read(t, filepath.Join(rules, name)), text) {
			t.Fatalf("%s lacks %q", name, text)
		}
	}
	placements, _ := h.env.WorkspaceItems(h.global)
	active := 0
	for _, row := range placements {
		if row.Kind == "rule" && row.State == "active" {
			active++
			if len(row.Paths) == 0 {
				t.Fatalf("rule without paths: %+v", row)
			}
		}
		if row.State == "drift" {
			t.Fatalf("drift after take-over: %+v", row)
		}
	}
	if active != 4 {
		t.Fatalf("active rules %d", active)
	}
	res, _ := h.env.TakeOver(api.ActionRequest{Action: api.ActionTakeOver, WorkspaceID: h.global, Kind: "rule", DryRun: true})
	if !strings.Contains(res.Refused, "no unmanaged rules to take over") {
		t.Fatalf("second take-over: %q", res.Refused)
	}
	updates, err := h.env.UpdateRules(true)
	if err != nil || len(updates) != 0 {
		t.Fatalf("update-rules after take-over %+v %v", updates, err)
	}
}

func TestTakeOverRulesRefusesWithoutWriting(t *testing.T) {
	cases := map[string]struct {
		edit func(h *ruleHome)
		want string
	}{
		"hand edit":      {func(h *ruleHome) { mustWrite(t, h.agentsMd, read(t, h.agentsMd)+"hand line\n", 0o600) }, "not the current rules-build output"},
		"unknown import": {func(h *ruleHome) { mustWrite(t, h.claudeMd, "@~/notes.md\n", 0o644) }, "imports ~/notes.md"},
		"stale catalog": {func(h *ruleHome) {
			mustWrite(t, filepath.Join(h.homes.Agents, "runtime", "claude.md"), "# Claude notes\nEdited.\n", 0o644)
		}, "run appraisal catalog scan first"},
		"new section": {func(h *ruleHome) {
			body := takeoverRules + "\n# Review\nRead it.\n"
			mustWrite(t, filepath.Join(h.homes.Agents, "RULES.md"), body, 0o644)
			mustWrite(t, h.agentsMd, generatedHeader+" -->\n\n"+strings.SplitN(body, "\n", 2)[1]+"\n# Codex notes\nCodex only.\n", 0o600)
		}, "run appraisal catalog scan first"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			h := newRuleHome(t)
			c.edit(h)
			claude, agents := read(t, h.claudeMd), read(t, h.agentsMd)
			res, err := h.env.TakeOver(api.ActionRequest{Action: api.ActionTakeOver, WorkspaceID: h.global, Kind: "rule"})
			if err != nil || !strings.Contains(res.Refused, c.want) || res.Run != "" {
				t.Fatalf("%+v %v", res, err)
			}
			if read(t, h.claudeMd) != claude || read(t, h.agentsMd) != agents || pathExists(filepath.Join(h.homes.Claude, "rules")) {
				t.Fatal("refused take-over wrote files")
			}
		})
	}
}
