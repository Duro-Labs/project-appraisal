package environment

import (
	"fmt"
	"slices"
	"testing"

	"appraisal/internal/locations"
)

func TestCapabilitiesCoverEveryCell(t *testing.T) {
	all := capabilities()
	if want := len(locations.Tools) * len(capabilityKinds) * len(capabilityScopes) * len(capabilityOps); len(all) != want {
		t.Fatalf("%d cells, want %d", len(all), want)
	}
	for _, c := range all {
		if c.Op == "exclude" && c.Scope == "global" && c.Supported {
			t.Fatalf("Global exclusion offered: %+v", c)
		}
		if !c.Supported && c.Reason == "" {
			t.Fatalf("unsupported cell without a reason: %+v", c)
		}
	}
}

func supportedCells(ops ...string) []string {
	var out []string
	for _, c := range capabilities() {
		if c.Supported && slices.Contains(ops, c.Op) {
			out = append(out, fmt.Sprintf("%s %s %s %s %s", c.Op, c.Tool, c.Kind, c.Scope, c.Setting))
		}
	}
	slices.Sort(out)
	return out
}

func TestSupportedExclusionsMatchTheProbes(t *testing.T) {
	want := []string{
		"exclude Claude plugin project enabledPlugins",
		"exclude Claude rule project claudeMdExcludes",
		"exclude Claude skill project skillOverrides",
	}
	if got := supportedCells("exclude"); !slices.Equal(got, want) {
		t.Fatalf("supported exclusions\n%v\nwant\n%v", got, want)
	}
}

func TestPluginActivationIsClaudeOnly(t *testing.T) {
	for _, scope := range capabilityScopes {
		for _, tool := range locations.Tools {
			c := capability(tool, "plugin", scope, "activate")
			if c.Supported != (tool == "Claude") {
				t.Fatalf("%+v", c)
			}
		}
	}
	if c := capability("Codex", "skill", "project", "exclude"); c.Reason != reasonCodexSkills {
		t.Fatalf("Codex skill reason %q", c.Reason)
	}
}

func TestHermesTakesSkillsOnly(t *testing.T) {
	for _, scope := range capabilityScopes {
		for _, kind := range capabilityKinds {
			c := capability("Hermes", kind, scope, "activate")
			if c.Supported != (kind == "skill") {
				t.Fatalf("%+v", c)
			}
		}
	}
	if c := capability("Hermes", "skill", "project", "exclude"); c.Supported || c.Reason != reasonHermes {
		t.Fatalf("Hermes exclusion %+v", c)
	}
}
