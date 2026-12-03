package ingest

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"appraisal/internal/catalog"
	"github.com/Duro-Labs/project-appraisal/agent-inventory/scan"
)

func (l *local) plugins() error {
	versions := map[string]catalog.Ref{}
	for _, plugin := range scan.InstalledPlugins(l.cfg.Scan.ClaudeHome) {
		if _, done := versions[plugin.InstallPath]; done {
			continue
		}
		files, notes := pluginFiles(plugin.InstallPath)
		if len(files) == 0 {
			continue
		}
		ws := l.global
		if plugin.ProjectPath != "" && plugin.Scope != "user" {
			project, err := l.workspace(plugin.ProjectPath, filepath.Join(plugin.ProjectPath, "_"))
			if err != nil {
				return err
			}
			ws = project
		}
		key, err := itemKey("plugin", plugin.Key, place{Global: true})
		if err != nil {
			return err
		}
		ref, err := l.c.PutVersion(catalog.NewVersion{Key: key, Kind: "plugin", Name: plugin.Key, Description: pluginDescription(plugin.InstallPath), Tools: []string{"Claude"}, Files: files, Notes: notes,
			Origin: catalog.Origin{SourceID: l.src, Path: plugin.InstallPath, Workspace: ws.key}})
		if err != nil {
			return fmt.Errorf("plugin %s: %w", plugin.Key, err)
		}
		l.report.add(ref)
		versions[plugin.InstallPath] = ref
	}
	for i, finding := range l.findings {
		if !strings.HasPrefix(finding.Reason, pluginReason("")) {
			continue
		}
		for install, ref := range versions {
			if strings.HasPrefix(finding.Path, install+string(filepath.Separator)) {
				l.findings[i].ItemID, l.findings[i].VersionID, l.findings[i].Reason = ref.ItemID, ref.VersionID, ""
				l.report.Skipped[finding.Reason]--
				if l.report.Skipped[finding.Reason] == 0 {
					delete(l.report.Skipped, finding.Reason)
				}
				break
			}
		}
	}
	return nil
}

func pluginFiles(install string) ([]catalog.File, []string) {
	var files []catalog.File
	var notes []string
	skills, _ := filepath.Glob(filepath.Join(install, "skills", "*", "SKILL.md"))
	for _, skill := range skills {
		bundle, bundleNotes, err := skillFiles(skill)
		if err != nil {
			notes = append(notes, fmt.Sprintf("unreadable: %s: %v", skill, err))
			continue
		}
		prefix := filepath.ToSlash(filepath.Join("skills", filepath.Base(filepath.Dir(skill)))) + "/"
		for _, file := range bundle {
			file.Path = prefix + file.Path
			files = append(files, file)
		}
		for _, note := range bundleNotes {
			notes = append(notes, prefix+note)
		}
	}
	manifest := filepath.Join(install, ".claude-plugin", "plugin.json")
	if _, err := os.Stat(manifest); err == nil {
		file, err := diskFile(".claude-plugin/plugin.json", manifest)
		if err == nil {
			files = append(files, file)
		} else {
			notes = append(notes, fmt.Sprintf("unreadable: %s: %v", manifest, err))
		}
	}
	return files, notes
}

func pluginDescription(install string) string {
	body, err := os.ReadFile(filepath.Join(install, ".claude-plugin", "plugin.json"))
	if err != nil {
		return ""
	}
	var manifest struct {
		Description string `json:"description"`
	}
	if json.Unmarshal(body, &manifest) != nil {
		return ""
	}
	return clip(manifest.Description)
}
