package artifact

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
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
	if !item.Global || (item.Provider != "Claude" && item.Provider != "Shared") {
		return ""
	}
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
