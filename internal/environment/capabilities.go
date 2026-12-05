package environment

import (
	"appraisal/internal/api"
	"appraisal/internal/locations"
)

var (
	capabilityKinds  = []string{"skill", "rule", "memory", "hook", "plugin"}
	capabilityScopes = []string{"global", "project"}
	capabilityOps    = []string{"activate", "exclude"}
)

// ruleExcludeByFile turns on Claude rule exclusion once each Global rule owns its own file.
var ruleExcludeByFile = false

const (
	reasonPerProject   = "exclusion is per project"
	reasonCodexSkills  = "Codex ignores skills.config in a project's .codex/config.toml (probed with codex-cli 0.173)"
	reasonNoSwitch     = "no per-folder switch"
	reasonClaudeHooks  = "Claude can only turn off all hooks in a folder"
	reasonNoGlobalMem  = "memories have no Global scope"
	reasonPlugins      = "plugins for Codex and Cursor are not managed"
	reasonRuleLayout   = "rule layout pending: Claude can only exclude whole rule files"
	reasonRulesLater   = "rule projection comes in phase 4c"
	reasonMemoryLater  = "memory projection comes in phase 4d"
	reasonProjectHooks = "project hook placements come in a later phase"
	reasonCursorHooks  = "Cursor hook entries are not supported yet"
	reasonMemoryClaude = "memories exist for Claude only"
)

func capability(tool, kind, scope, op string) api.Capability {
	c := api.Capability{Tool: tool, Kind: kind, Scope: scope, Op: op}
	unsupported := func(reason string) api.Capability { c.Reason = reason; return c }
	supported := func(setting string) api.Capability { c.Supported, c.Setting = true, setting; return c }
	if op == "exclude" {
		switch {
		case scope == "global":
			return unsupported(reasonPerProject)
		case kind == "memory":
			return unsupported(reasonNoGlobalMem)
		case kind == "plugin" && tool != "Claude":
			return unsupported(reasonPlugins)
		case tool == "Cursor":
			return unsupported(reasonNoSwitch)
		case tool == "Codex" && kind == "skill":
			return unsupported(reasonCodexSkills)
		case tool == "Codex":
			return unsupported(reasonNoSwitch)
		case kind == "hook":
			return unsupported(reasonClaudeHooks)
		case kind == "plugin":
			return supported("enabledPlugins")
		case kind == "skill":
			return supported("skillOverrides")
		case kind == "rule" && ruleExcludeByFile:
			return supported("claudeMdExcludes")
		case kind == "rule":
			return unsupported(reasonRuleLayout)
		}
	}
	switch kind {
	case "skill":
		return supported("")
	case "plugin":
		if tool != "Claude" {
			return unsupported(reasonPlugins)
		}
		return supported("enabledPlugins")
	case "hook":
		switch {
		case tool == "Cursor":
			return unsupported(reasonCursorHooks)
		case scope == "project":
			return unsupported(reasonProjectHooks)
		}
		return supported("")
	case "rule":
		return unsupported(reasonRulesLater)
	case "memory":
		if tool != "Claude" {
			return unsupported(reasonMemoryClaude)
		}
		return unsupported(reasonMemoryLater)
	}
	return unsupported("unknown kind " + kind)
}

func capabilities() []api.Capability {
	var out []api.Capability
	for _, kind := range capabilityKinds {
		for _, scope := range capabilityScopes {
			for _, op := range capabilityOps {
				for _, tool := range locations.Tools {
					out = append(out, capability(tool, kind, scope, op))
				}
			}
		}
	}
	return out
}

func (e *Env) Capabilities() []api.Capability { return capabilities() }

func kindCapabilities(kind string) []api.Capability {
	out := []api.Capability{}
	for _, c := range capabilities() {
		if c.Kind == kind {
			out = append(out, c)
		}
	}
	return out
}
