package environment

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"appraisal/internal/api"
	"appraisal/internal/catalog"
	"appraisal/internal/ingest"
	"appraisal/internal/locations"
	"github.com/Duro-Labs/project-appraisal/agent-inventory/scan"
)

func (e *Env) TakeOver(req api.ActionRequest) (api.ActionResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if req.Kind == "hook" {
		return e.takeOverHooks(req)
	}
	if req.Kind == "plugin" {
		return e.takeOverPlugins(req)
	}
	if req.Kind == "memory" {
		return e.takeOverMemories(req)
	}
	if req.Kind == "rule" {
		return e.takeOverRules(req)
	}
	pl := &plan{action: api.ActionTakeOver, workspaces: []int64{req.WorkspaceID}}
	if req.Kind != "" && req.Kind != "skill" {
		pl.refused = "only skills, hooks, plugins, memories and rules can be taken over"
		return e.finish(pl, req)
	}
	if req.WorkspaceID == 0 {
		return api.ActionResult{}, badRequest("take_over needs WorkspaceID")
	}
	ws, err := e.Catalog.WorkspaceInfo(req.WorkspaceID)
	if err != nil {
		return api.ActionResult{}, err
	}
	scope := "project"
	if ws.Global {
		scope = "global"
	}
	locations := e.Table.For("skill", scope)
	type folder struct{ path, workspace string }
	folders := []folder{}
	for _, loc := range locations {
		if !loc.Confirmed {
			pl.refused = fmt.Sprintf("location %s is not confirmed by the live probe", loc.ID)
			return e.finish(pl, req)
		}
		paths := ws.Paths
		if ws.Global {
			paths = []string{""}
		}
		for _, path := range paths {
			if path != "" {
				info, err := os.Stat(path)
				if err != nil || !info.IsDir() {
					pl.warnings = append(pl.warnings, fmt.Sprintf("workspace path %s is missing; skipped", path))
					continue
				}
			}
			dir := loc.Resolve(e.Homes, path)
			if err := safeLocation(loc, e.Homes, path); err != nil {
				pl.refused = err.Error()
				return e.finish(pl, req)
			}
			if ws.Global {
				if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
					pl.refused = dir + " is still a git set repo; dissolve the sets first"
					return e.finish(pl, req)
				}
			}
			folders = append(folders, folder{dir, path})
		}
	}
	projected := map[string]bool{}
	placements, err := e.Catalog.Placements(catalog.PlacementFilter{})
	if err != nil {
		return api.ActionResult{}, err
	}
	for _, placement := range placements {
		rows, err := e.Catalog.Projections(placement.ID)
		if err != nil {
			return api.ActionResult{}, err
		}
		for _, row := range rows {
			projected[row.Root] = true
		}
	}
	found, err := e.Catalog.UnmanagedSkills(ws.ID)
	if err != nil {
		return api.ActionResult{}, err
	}
	seen, removed := map[string]bool{}, map[string]bool{}
	for _, skill := range found {
		root := filepath.Dir(skill.Path)
		var owner string
		for _, folder := range folders {
			if filepath.Dir(root) == folder.path {
				owner = folder.workspace
				break
			}
		}
		if owner == "" && !ws.Global {
			continue
		}
		if ws.Global && !slices.ContainsFunc(folders, func(f folder) bool { return filepath.Dir(root) == f.path }) {
			continue
		}
		seen[root] = true
		if projected[root] {
			continue
		}
		info, err := os.Lstat(root)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return api.ActionResult{}, err
		}
		if owner != "" {
			checkout, _, ok := scan.Checkout(root)
			if ok {
				rel, err := filepath.Rel(checkout, root)
				if err != nil {
					return api.ActionResult{}, err
				}
				out, err := e.git(checkout, "ls-files", "--", filepath.ToSlash(rel))
				if err != nil {
					return api.ActionResult{}, err
				}
				if strings.TrimSpace(string(out)) != "" {
					pl.warnings = append(pl.warnings, fmt.Sprintf("%s is tracked in git in %s; left in place", filepath.ToSlash(rel), owner))
					continue
				}
			}
		}
		if info.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(root)
			if err != nil {
				return api.ActionResult{}, err
			}
			pl.ops = append(pl.ops, op{Kind: "remove", Path: root, Detail: "linked skill folder → " + target})
			removed[root] = true
			continue
		}
		if !info.IsDir() {
			continue
		}
		files, notes, err := ingest.SkillFiles(skill.Path)
		if err != nil {
			pl.warnings = append(pl.warnings, fmt.Sprintf("%s could not be read; left in place: %v", root, err))
			continue
		}
		if len(notes) > 0 || holdsSkippedEntries(root) {
			pl.warnings = append(pl.warnings, root+" holds files outside the catalog; left in place")
			continue
		}
		if _, err = e.Catalog.VersionByDigest(skill.ItemID, catalog.Digest(files)); err != nil {
			if !errors.Is(err, catalog.ErrNotFound) {
				return api.ActionResult{}, err
			}
			pl.warnings = append(pl.warnings, fmt.Sprintf("%s changed since the last scan; left in place (re-run appraisal catalog scan)", root))
			continue
		}
		pl.ops = append(pl.ops, op{Kind: "remove_tree", Path: root, Detail: "in catalog as " + skill.Name, SHA: catalog.Digest(files)})
		removed[root] = true
	}
	for _, folder := range folders {
		entries, err := os.ReadDir(folder.path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return api.ActionResult{}, err
		}
		for _, entry := range entries {
			root := filepath.Join(folder.path, entry.Name())
			if seen[root] || projected[root] {
				continue
			}
			if _, err := os.Stat(filepath.Join(root, "SKILL.md")); err == nil {
				pl.warnings = append(pl.warnings, root+" is not in the catalog; left in place")
			}
		}
	}
	if ws.Global && e.HermesSkills != "" {
		links, _ := os.ReadDir(e.HermesSkills)
		for _, entry := range links {
			path := filepath.Join(e.HermesSkills, entry.Name())
			info, err := os.Lstat(path)
			if err != nil || info.Mode()&os.ModeSymlink == 0 {
				continue
			}
			target, err := os.Readlink(path)
			if err != nil {
				continue
			}
			if !filepath.IsAbs(target) {
				target = filepath.Join(e.HermesSkills, target)
			}
			target = filepath.Clean(target)
			for root := range removed {
				if target == root || strings.HasPrefix(target, root+string(filepath.Separator)) {
					pl.warnings = append(pl.warnings, "Hermes link "+path+" will point at a removed folder")
				}
			}
		}
	}
	slices.SortFunc(pl.ops, func(a, b op) int { return strings.Compare(a.Path, b.Path) })
	pl.commit = func() error {
		return e.Catalog.SetTakeover(catalog.Takeover{WorkspaceID: ws.ID, Kind: "skill", At: time.Now().Unix()})
	}
	return e.finish(pl, req)
}

func holdsSkippedEntries(root string) bool {
	found := false
	filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			found = true
			return fs.SkipAll
		}
		if path != root && (scan.SkipInBundle(d.Name()) || d.Type()&(fs.ModeNamedPipe|fs.ModeSocket|fs.ModeDevice|fs.ModeIrregular) != 0) {
			found = true
			return fs.SkipAll
		}
		return nil
	})
	return found
}

func safeLocation(loc locations.Location, homes locations.Homes, workspace string) error {
	dir := loc.Resolve(homes, workspace)
	base := workspace
	if base == "" {
		base = homeOf(loc, homes)
	}
	rel, err := filepath.Rel(base, dir)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return fmt.Errorf("location %s is outside its home", loc.ID)
	}
	current := base
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if errors.Is(err, fs.ErrNotExist) {
			break
		}
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			target, _ := os.Readlink(current)
			return fmt.Errorf("%s linked to %s: take over or unlink first", current, target)
		}
		if !info.IsDir() {
			return fmt.Errorf("%s is not a folder", current)
		}
	}
	return nil
}
