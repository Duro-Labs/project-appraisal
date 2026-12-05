package environment

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"appraisal/internal/catalog"
	"github.com/Duro-Labs/project-appraisal/agent-inventory/scan"
)

const (
	memoryLocation = "claude-memory"
	memoryIndex    = "MEMORY.md"
	maxProjectKey  = 200
)

type memoryFolder struct{ root, dir, index string }

func (e *Env) movedMemory(ws catalog.WorkspaceInfo) string {
	files := []string{filepath.Join(e.Homes.Claude, "settings.json"), filepath.Join(e.Homes.Claude, "settings.local.json")}
	for _, path := range slices.Sorted(slices.Values(ws.Paths)) {
		files = append(files, filepath.Join(path, ".claude", "settings.json"), filepath.Join(path, ".claude", "settings.local.json"))
	}
	for _, file := range files {
		body, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		var settings map[string]json.RawMessage
		if json.Unmarshal(body, &settings) != nil {
			continue
		}
		if _, ok := settings["autoMemoryDirectory"]; ok {
			return file
		}
	}
	return ""
}

func memoryRoot(path string) (string, string) {
	checkout, common, ok := scan.Checkout(filepath.Join(path, ".claude"))
	if !ok {
		return path, ""
	}
	if filepath.Base(common) != ".git" {
		return "", fmt.Sprintf("%s: bare repository, Claude's memory folder is unknown", path)
	}
	if main := filepath.Dir(common); main != checkout {
		if info, err := os.Stat(filepath.Join(checkout, ".git")); err == nil && !info.IsDir() {
			return main, ""
		}
	}
	return checkout, ""
}

func (e *Env) memoryFolders(ws catalog.WorkspaceInfo) ([]memoryFolder, []string, string, error) {
	if ws.Global {
		return nil, nil, "Claude has no global memory folder: add the memory to a project", nil
	}
	if file := e.movedMemory(ws); file != "" {
		return nil, nil, fmt.Sprintf("Claude memory for %s is moved by autoMemoryDirectory in %s; not supported", ws.Name, file), nil
	}
	var warnings []string
	var folders []memoryFolder
	for _, path := range slices.Sorted(slices.Values(ws.Paths)) {
		if info, err := os.Stat(path); err != nil || !info.IsDir() {
			warnings = append(warnings, fmt.Sprintf("workspace path %s is missing; skipped", path))
			continue
		}
		root, why := memoryRoot(path)
		if why != "" {
			return nil, warnings, why, nil
		}
		if slices.ContainsFunc(folders, func(f memoryFolder) bool { return f.root == root }) {
			continue
		}
		key := scan.ClaudeProjectName(root)
		if len(key) > maxProjectKey {
			return nil, warnings, fmt.Sprintf("%s: Claude's project folder name would be longer than %d characters; not supported", root, maxProjectKey), nil
		}
		dir := filepath.Join(e.Homes.Claude, "projects", key, "memory")
		if link, target, ok := e.linkedOnTheWay(dir); ok {
			return nil, warnings, fmt.Sprintf("%s linked to %s: take over or unlink first", link, target), nil
		}
		if info, err := os.Lstat(dir); err == nil && !info.IsDir() {
			return nil, warnings, dir + " is not a folder", nil
		} else if err != nil && !os.IsNotExist(err) {
			return nil, warnings, "", err
		}
		folders = append(folders, memoryFolder{root: root, dir: dir, index: filepath.Join(dir, memoryIndex)})
	}
	return folders, warnings, "", nil
}
