package ingest

import (
	"bytes"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Duro-Labs/project-appraisal/agent-inventory/scan"
)

var (
	covered    = []string{"Claude", "Codex", "Cursor"}
	skillTools = []string{"Claude", "Codex", "Cursor", "Hermes"}
)

const (
	reasonHookConfig  = "hook config file: its entries are recorded as hook bindings"
	reasonMemoryIndex = "memory index: rebuilt from the memory items"
	reasonEmpty       = "empty file"
	reasonNotCovered  = "no Claude, Codex or Cursor location loads it"
	reasonNotRun      = "no Claude, Codex or Cursor hook config runs it"
	reasonPreamble    = "text before the first section heading"
)

func pluginReason(key string) string { return "part of plugin " + key }

type candidate struct {
	Kind, Tool, Name, Scope, Path string
	Also, RunBy                   []string
	Global                        bool
	Builtin, Plugin               string
	Body                          []byte
}

func classify(c candidate) ([]string, string) {
	switch {
	case c.Kind == "hook" && !scan.HookFile(c.Name):
		return nil, reasonHookConfig
	case c.Kind == "memory" && c.Name == "MEMORY.md":
		return nil, reasonMemoryIndex
	case c.Plugin != "":
		return nil, pluginReason(c.Plugin)
	case c.Body != nil && (c.Kind == "rule" || c.Kind == "memory") && len(bytes.TrimSpace(c.Body)) == 0:
		return nil, reasonEmpty
	}
	var tools []string
	switch c.Kind {
	case "skill":
		for _, tool := range append([]string{c.Tool}, c.Also...) {
			if tool == "Shared" || slices.Contains(skillTools, tool) {
				tools = slices.Clone(skillTools)
			}
		}
	case "memory":
		if c.Tool == "Claude" {
			tools = []string{"Claude"}
		}
	case "hook":
		if !c.Global {
			if slices.Contains(covered, c.Tool) {
				tools = []string{c.Tool}
			}
			break
		}
		for _, tool := range covered {
			if slices.Contains(c.RunBy, tool) {
				tools = append(tools, tool)
			}
		}
		if len(tools) == 0 {
			return nil, reasonNotRun
		}
	case "rule":
		tools = ruleTools(c)
	}
	if len(tools) == 0 {
		return nil, reasonNotCovered
	}
	return tools, ""
}

func ruleTools(c candidate) []string {
	slash := filepath.ToSlash(c.Path)
	switch {
	case slices.Contains(covered, c.Tool):
		return []string{c.Tool}
	case c.Tool == "Shared" && c.Name == "RULES.md":
		return []string{"Claude", "Codex"}
	case c.Tool == "Shared" && strings.Contains(slash, "/runtime/"):
		for _, tool := range covered {
			if strings.EqualFold(strings.TrimSuffix(c.Name, ".md"), tool) {
				return []string{tool}
			}
		}
	case c.Tool == "Project" && strings.HasSuffix(slash, "/.codex/AGENTS.md"):
		return []string{"Codex"}
	case c.Tool == "Project" && c.Name == "AGENTS.md":
		return slices.Clone(covered)
	case c.Tool == "Project" && c.Name == "CLAUDE.md":
		return []string{"Claude"}
	}
	return nil
}
