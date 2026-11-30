package artifact

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
)

type plugin struct {
	key, scope, installPath, projectPath string
	enabled                              bool
}

// installedPlugins reads Claude's installed_plugins.json; a user plugin is on when settings.json enables it, a project plugin when its project's settings do.
func installedPlugins(claudeHome string) []plugin {
	var installed struct {
		Plugins map[string][]struct {
			Scope       string `json:"scope"`
			InstallPath string `json:"installPath"`
			ProjectPath string `json:"projectPath"`
		} `json:"plugins"`
	}
	body, err := os.ReadFile(under(claudeHome, "plugins", "installed_plugins.json"))
	if err != nil || json.Unmarshal(body, &installed) != nil {
		return nil
	}
	userEnabled := enabledPlugins(under(claudeHome, "settings.json"), under(claudeHome, "settings.local.json"))
	var out []plugin
	for key, installs := range installed.Plugins {
		for _, install := range installs {
			p := plugin{key: key, scope: install.Scope, installPath: install.InstallPath, projectPath: install.ProjectPath}
			if install.ProjectPath != "" && install.Scope != "user" {
				p.enabled = enabledPlugins(filepath.Join(install.ProjectPath, ".claude", "settings.json"), filepath.Join(install.ProjectPath, ".claude", "settings.local.json"))[key]
			} else {
				p.enabled = userEnabled[key]
			}
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].key+out[i].installPath < out[j].key+out[j].installPath })
	return out
}

func enabledPlugins(paths ...string) map[string]bool {
	enabled := map[string]bool{}
	for _, path := range paths {
		var settings struct {
			EnabledPlugins map[string]bool `json:"enabledPlugins"`
		}
		body, err := os.ReadFile(path)
		if err != nil || json.Unmarshal(body, &settings) != nil {
			continue
		}
		for key, on := range settings.EnabledPlugins {
			enabled[key] = on
		}
	}
	return enabled
}
