package scan

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
)

type Plugin struct {
	Key, Scope, InstallPath, ProjectPath string
	Enabled                              bool
}

// InstalledPlugins reads Claude's installed_plugins.json; a user plugin is on when settings.json enables it, a project plugin when its project's settings do.
func InstalledPlugins(claudeHome string) []Plugin {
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
	var out []Plugin
	for key, installs := range installed.Plugins {
		for _, install := range installs {
			p := Plugin{Key: key, Scope: install.Scope, InstallPath: install.InstallPath, ProjectPath: install.ProjectPath}
			if install.ProjectPath != "" && install.Scope != "user" {
				p.Enabled = enabledPlugins(filepath.Join(install.ProjectPath, ".claude", "settings.json"), filepath.Join(install.ProjectPath, ".claude", "settings.local.json"))[key]
			} else {
				p.Enabled = userEnabled[key]
			}
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key+out[i].InstallPath < out[j].Key+out[j].InstallPath })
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
