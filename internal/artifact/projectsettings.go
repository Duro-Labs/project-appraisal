package artifact

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
)

type claudeProject struct {
	DisableAllHooks  *bool             `json:"disableAllHooks"`
	ClaudeMdExcludes []string          `json:"claudeMdExcludes"`
	SkillOverrides   map[string]string `json:"skillOverrides"`
	source           string
}

// pathQuery returns the existing directory an absolute or ~ query names, else "".
func pathQuery(query string) string {
	if rest, ok := strings.CutPrefix(query, "~/"); ok {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		query = filepath.Join(home, rest)
	}
	if !filepath.IsAbs(query) {
		return ""
	}
	dir := filepath.Clean(query)
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return ""
	}
	return dir
}

func loadClaudeProject(dir string) (claudeProject, bool) {
	var merged claudeProject
	found := false
	if dir == "" {
		return merged, false
	}
	for _, name := range []string{"settings.json", "settings.local.json"} {
		path := filepath.Join(dir, ".claude", name)
		body, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var layer claudeProject
		if json.Unmarshal(body, &layer) != nil {
			continue
		}
		found = true
		merged.source = path
		if layer.DisableAllHooks != nil {
			merged.DisableAllHooks = layer.DisableAllHooks
		}
		if layer.ClaudeMdExcludes != nil {
			merged.ClaudeMdExcludes = layer.ClaudeMdExcludes
		}
		for skill, mode := range layer.SkillOverrides {
			if merged.SkillOverrides == nil {
				merged.SkillOverrides = map[string]string{}
			}
			merged.SkillOverrides[skill] = mode
		}
	}
	return merged, found
}

func (p claudeProject) turnsOff(item Item) string {
	switch item.Kind {
	case "hook":
		if p.DisableAllHooks != nil && *p.DisableAllHooks {
			return "disableAllHooks"
		}
	case "rule", "memory":
		for _, pattern := range p.ClaudeMdExcludes {
			if globMatch(pattern, item.Path) {
				return "claudeMdExcludes"
			}
		}
	case "skill":
		for skill, mode := range p.SkillOverrides {
			if mode != "off" {
				continue
			}
			if _, name, ok := strings.Cut(skill, ":"); ok {
				skill = name
			}
			if skill == item.Name {
				return "skillOverrides"
			}
		}
	}
	return ""
}

type codexProject struct {
	Features struct {
		Hooks *bool `toml:"hooks"`
	} `toml:"features"`
	source string
}

// loadCodexProject reads dir/.codex/config.toml, which Codex honors only for a trusted dir.
func loadCodexProject(dir, codexHome string) (codexProject, bool) {
	var project codexProject
	if dir == "" || codexHome == "" {
		return project, false
	}
	var user struct {
		Projects map[string]struct {
			TrustLevel string `toml:"trust_level"`
		} `toml:"projects"`
	}
	if _, err := toml.DecodeFile(filepath.Join(codexHome, "config.toml"), &user); err != nil || user.Projects[dir].TrustLevel != "trusted" {
		return project, false
	}
	path := filepath.Join(dir, ".codex", "config.toml")
	if _, err := toml.DecodeFile(path, &project); err != nil {
		return project, false
	}
	project.source = path
	return project, true
}

func (p codexProject) turnsOff(item Item) string {
	if item.Kind == "hook" && p.Features.Hooks != nil && !*p.Features.Hooks {
		return "features.hooks = false"
	}
	return ""
}

// loadedBy names the tools that read a global item; Shared rules reach Codex only through its generated AGENTS.md.
func loadedBy(item Item) []string {
	if len(item.RunBy) > 0 {
		return item.RunBy
	}
	var tools []string
	for _, provider := range append([]string{item.Provider}, item.Also...) {
		switch provider {
		case "Claude", "Codex", "Hermes":
			tools = append(tools, provider)
		case "Shared":
			if item.Kind == "hook" || item.Kind == "skill" {
				tools = append(tools, "Claude", "Codex")
			} else {
				tools = append(tools, "Claude")
			}
		}
	}
	slices.Sort(tools)
	return slices.Compact(tools)
}

func applyProjectSettings(items []Item, cfg Config, dir string) {
	claude, hasClaude := loadClaudeProject(dir)
	codex, hasCodex := loadCodexProject(dir, cfg.CodexHome)
	if !hasClaude && !hasCodex {
		return
	}
	for i, item := range items {
		if !item.Global {
			continue
		}
		tools := loadedBy(item)
		offFor := map[string]string{}
		for _, tool := range tools {
			switch {
			case tool == "Claude" && hasClaude:
				if key := claude.turnsOff(item); key != "" {
					offFor[tool] = key + " in " + claude.source
				}
			case tool == "Codex" && hasCodex:
				if key := codex.turnsOff(item); key != "" {
					offFor[tool] = key + " in " + codex.source
				}
			}
		}
		if len(offFor) == 0 {
			continue
		}
		items[i].OffFor = offFor
		if len(offFor) == len(tools) {
			reasons := make([]string, 0, len(tools))
			for _, tool := range tools {
				reasons = append(reasons, offFor[tool])
			}
			items[i].Off = strings.Join(reasons, "; ")
		}
	}
}

func globMatch(pattern, path string) bool {
	var re strings.Builder
	re.WriteString("^")
	for i := 0; i < len(pattern); i++ {
		switch c := pattern[i]; {
		case c == '*' && i+1 < len(pattern) && pattern[i+1] == '*':
			re.WriteString(".*")
			i++
		case c == '*':
			re.WriteString("[^/]*")
		case c == '?':
			re.WriteString("[^/]")
		default:
			re.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	re.WriteString("$")
	matched, err := regexp.MatchString(re.String(), path)
	return err == nil && matched
}
