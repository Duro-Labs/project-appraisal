package environment

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"appraisal/internal/api"
	"appraisal/internal/catalog"
	"appraisal/internal/envfs"
	"github.com/Duro-Labs/project-appraisal/agent-inventory/scan"
)

func (e *Env) Drift(placementID int64) ([]api.DriftFile, error) {
	out := []api.DriftFile{}
	p, err := e.Catalog.PlacementByID(placementID)
	if err != nil {
		return nil, err
	}
	if p.State != "active" {
		return out, nil
	}
	item, err := e.Catalog.ItemInfo(p.ItemID)
	if err != nil {
		return nil, err
	}
	if item.Kind == "hook" {
		return e.hookDrift(p)
	}
	if item.Kind == "plugin" {
		rows, err := e.Catalog.SettingEntries(p.ID)
		if err != nil {
			return nil, err
		}
		return settingsDrift(rows), nil
	}
	if item.Kind == "memory" {
		return e.memoryDrift(p)
	}
	if item.Kind == "rule" {
		blocks, err := e.Catalog.RuleBlocks(p.ID)
		if err != nil {
			return nil, err
		}
		if len(blocks) > 0 {
			return e.ruleDrift(blocks), nil
		}
	}
	rows, err := e.Catalog.Projections(p.ID)
	if err != nil {
		return nil, err
	}
	known, roots := map[string]bool{}, map[string]bool{}
	for _, row := range rows {
		known[row.Path], roots[row.Root] = true, true
		if row.Type == "dir" {
			info, err := os.Lstat(row.Path)
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return nil, err
			}
			if err == nil && !info.IsDir() {
				out = append(out, api.DriftFile{Path: row.Path, Status: "changed"})
			}
			continue
		}
		st, err := envfs.Stat(row.Path)
		if err != nil {
			return nil, err
		}
		switch {
		case st.Type == "absent":
			out = append(out, api.DriftFile{Path: row.Path, Status: "missing"})
		case drifted(st, row.Type, row.SHA, row.Mode, row.Link):
			out = append(out, api.DriftFile{Path: row.Path, Status: "changed"})
		}
	}
	for root := range roots {
		if _, err := os.Lstat(root); errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return nil, err
		}
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if path != root && scan.SkipInBundle(d.Name()) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if path != root && !known[path] {
				out = append(out, api.DriftFile{Path: path, Status: "added"})
				if d.IsDir() {
					return filepath.SkipDir
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	ws, err := e.Catalog.WorkspaceInfo(p.WorkspaceID)
	if err != nil {
		return nil, err
	}
	scope := "project"
	if ws.Global {
		scope = "global"
	}
	kind := "skill"
	if item.Kind == "rule" {
		kind = "rule"
	}
	choice, err := e.Table.Choose(kind, scope, p.Tools)
	if err != nil {
		return nil, err
	}
	paths := ws.Paths
	if ws.Global {
		paths = []string{""}
	}
	for _, path := range paths {
		if path != "" {
			info, err := os.Stat(path)
			if err != nil || !info.IsDir() {
				continue
			}
		}
		for _, loc := range choice.Locations {
			root := filepath.Join(loc.Resolve(e.Homes, path), item.Name)
			if !roots[root] {
				out = append(out, api.DriftFile{Path: root, Status: "missing"})
			}
		}
	}
	slices.SortFunc(out, func(a, b api.DriftFile) int { return strings.Compare(a.Path, b.Path) })
	return out, nil
}

func (e *Env) placed(req api.ActionRequest) (catalog.ItemInfo, catalog.WorkspaceInfo, catalog.Placement, error) {
	if req.ItemID == 0 || req.WorkspaceID == 0 {
		return catalog.ItemInfo{}, catalog.WorkspaceInfo{}, catalog.Placement{}, badRequest("item and workspace are required")
	}
	item, err := e.Catalog.ItemInfo(req.ItemID)
	if err != nil {
		return item, catalog.WorkspaceInfo{}, catalog.Placement{}, err
	}
	ws, err := e.Catalog.WorkspaceInfo(req.WorkspaceID)
	if err != nil {
		return item, ws, catalog.Placement{}, err
	}
	p, err := e.Catalog.Placement(item.ID, ws.ID)
	if errors.Is(err, catalog.ErrNotFound) {
		err = badRequest("item is not placed in workspace")
	}
	return item, ws, p, err
}

func (e *Env) ChooseVersion(req api.ActionRequest) (api.ActionResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	item, ws, p, err := e.placed(req)
	if err != nil {
		return api.ActionResult{}, err
	}
	if item.Kind == "hook" {
		return e.refuse(req, "hook scripts run from their edit location; edit the script there and use Update from source")
	}
	owner, err := e.Catalog.VersionOf(req.VersionID)
	if errors.Is(err, catalog.ErrNotFound) || (err == nil && owner != item.ID) {
		return api.ActionResult{}, badRequest("version %d is not a version of item %d", req.VersionID, item.ID)
	}
	if err != nil {
		return api.ActionResult{}, err
	}
	p.VersionID = req.VersionID
	p.Pinned = true
	if p.State != "active" {
		pl := &plan{action: req.Action, keys: []catalog.PlacementKey{{ItemID: item.ID, WorkspaceID: ws.ID}}}
		pl.commit = func() error { _, err := e.Catalog.SavePlacement(catalog.PlacementChange{Placement: p}); return err }
		return e.finish(pl, req)
	}
	pl, err := e.placementPlan(req.Action, item, ws, p, true, options{})
	if err != nil {
		return api.ActionResult{}, err
	}
	return e.finish(pl, req)
}

func (e *Env) RevertDrift(req api.ActionRequest) (api.ActionResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if req.Kind == "exclusion" {
		return e.revertSettingsDrift(req)
	}
	item, ws, p, err := e.placed(req)
	if err != nil {
		return api.ActionResult{}, err
	}
	if item.Kind == "plugin" {
		if p.State != "active" {
			return api.ActionResult{}, badRequest("placement is inactive")
		}
		return e.revertSettingsDrift(req)
	}
	if p.State != "active" {
		return api.ActionResult{}, badRequest("placement is inactive")
	}
	if item.Kind == "hook" {
		return e.revertHookDrift(req, item, ws, p)
	}
	if item.Kind == "memory" {
		return e.revertMemoryDrift(req, item, ws, p)
	}
	if item.Kind == "rule" {
		blocks, err := e.Catalog.RuleBlocks(p.ID)
		if err != nil {
			return api.ActionResult{}, err
		}
		if len(blocks) > 0 {
			return e.revertRuleDrift(req, item, p, blocks)
		}
	}
	drift, err := e.Drift(p.ID)
	if err != nil {
		return api.ActionResult{}, err
	}
	pl, err := e.project(req.Action, item, ws, p, true, options{overwriteDrift: true})
	if err != nil {
		return api.ActionResult{}, err
	}
	if pl.refused != "" {
		return e.finish(pl, req)
	}
	var added []op
	for _, d := range drift {
		if d.Status == "added" {
			kind := "remove"
			if info, err := os.Lstat(d.Path); err == nil && info.IsDir() {
				kind = "remove_tree"
			} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return api.ActionResult{}, err
			}
			added = append(added, op{Kind: kind, Path: d.Path, Detail: "added on disk: backed up"})
		}
	}
	slices.SortFunc(added, func(a, b op) int { return strings.Compare(b.Path, a.Path) })
	pl.ops = append(added, pl.ops...)
	return e.finish(pl, req)
}

var errSkillGone = errors.New("SKILL.md is gone")

func (e *Env) refuse(req api.ActionRequest, why string) (api.ActionResult, error) {
	return e.finish(&plan{action: req.Action, refused: why}, req)
}

func readRoot(root string, previous []catalog.File) ([]catalog.File, []string, error) {
	old := map[string]catalog.File{}
	for _, f := range previous {
		old[f.Path] = f
	}
	var files []catalog.File
	var notes []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == root {
			return nil
		}
		if scan.SkipInBundle(d.Name()) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		f := catalog.File{Path: filepath.ToSlash(rel)}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			f.Link, err = os.Readlink(path)
			if err != nil {
				return err
			}
			if prior, ok := old[f.Path]; ok && prior.Link == f.Link {
				f.Content, f.Mode = prior.Content, prior.Mode
			} else if target, err := os.Stat(path); err == nil && target.Mode().IsRegular() {
				f.Content, err = os.ReadFile(path)
				if err != nil {
					return err
				}
				f.Mode = uint32(target.Mode().Perm())
			} else {
				f.Mode = 0o644
				notes = append(notes, fmt.Sprintf("link target missing: %s -> %s", f.Path, f.Link))
			}
		} else if info.Mode().IsRegular() {
			f.Content, err = os.ReadFile(path)
			if err != nil {
				return err
			}
			f.Mode = uint32(info.Mode().Perm())
		} else {
			return fmt.Errorf("%s: unsupported entry", path)
		}
		f.SHA = fmt.Sprintf("%x", sha256.Sum256(f.Content))
		files = append(files, f)
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	if !slices.ContainsFunc(files, func(f catalog.File) bool { return f.Path == "SKILL.md" }) {
		return nil, nil, errSkillGone
	}
	return files, notes, nil
}

func (e *Env) AdoptDrift(req api.ActionRequest) (api.ActionResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if req.Kind == "exclusion" {
		return e.adoptSettingsDrift(req)
	}
	item, ws, p, err := e.placed(req)
	if err != nil {
		return api.ActionResult{}, err
	}
	if item.Kind == "plugin" {
		if p.State != "active" {
			return api.ActionResult{}, badRequest("placement is inactive")
		}
		return e.adoptSettingsDrift(req)
	}
	if p.State != "active" {
		return api.ActionResult{}, badRequest("placement is inactive")
	}
	if item.Kind == "hook" {
		return e.adoptHookDrift(req, item, ws, p)
	}
	if item.Kind == "memory" {
		return e.adoptMemoryDrift(req, item, ws, p)
	}
	if item.Kind == "rule" {
		blocks, err := e.Catalog.RuleBlocks(p.ID)
		if err != nil {
			return api.ActionResult{}, err
		}
		if len(blocks) > 0 {
			return e.adoptRuleDrift(req, item, ws, p, blocks)
		}
	}
	drift, err := e.Drift(p.ID)
	if err != nil {
		return api.ActionResult{}, err
	}
	if len(drift) == 0 {
		return e.refuse(req, "no drift to adopt")
	}
	rows, err := e.Catalog.Projections(p.ID)
	if err != nil {
		return api.ActionResult{}, err
	}
	roots := map[string]bool{}
	for _, row := range rows {
		for _, d := range drift {
			if d.Path == row.Root || strings.HasPrefix(d.Path, row.Root+string(filepath.Separator)) {
				roots[row.Root] = true
			}
		}
	}
	var choices []string
	for root := range roots {
		choices = append(choices, root)
	}
	slices.Sort(choices)
	if len(choices) == 0 {
		return e.refuse(req, "no projected root to adopt")
	}
	previous, err := e.Catalog.VersionFiles(p.VersionID)
	if err != nil {
		return api.ActionResult{}, err
	}
	selected := req.Path
	if selected == "" {
		selected = choices[0]
	}
	if !roots[selected] {
		return e.refuse(req, "pick the copy to adopt: "+strings.Join(choices, ", "))
	}
	files, notes, err := readRoot(selected, previous)
	if errors.Is(err, errSkillGone) {
		return e.refuse(req, err.Error())
	}
	if err != nil {
		return api.ActionResult{}, err
	}
	if req.Path == "" && len(choices) > 1 {
		want := catalog.Digest(files)
		for _, root := range choices[1:] {
			other, _, err := readRoot(root, previous)
			if errors.Is(err, errSkillGone) {
				return e.refuse(req, err.Error())
			}
			if err != nil {
				return api.ActionResult{}, err
			}
			if catalog.Digest(other) != want {
				return e.refuse(req, "pick the copy to adopt: "+strings.Join(choices, ", "))
			}
		}
	}
	pl, err := e.project(req.Action, item, ws, p, true, options{overwriteDrift: true, files: files})
	if err != nil {
		return api.ActionResult{}, err
	}
	if pl.refused != "" {
		return e.finish(pl, req)
	}
	pl.ops = append([]op{{Kind: "save_version", Path: selected, Detail: fmt.Sprintf("save %s as a new version of %s", selected, item.Name)}}, pl.ops...)
	pl.commit = func() error {
		src, err := e.Catalog.AddSource(catalog.Source{Kind: "adopt", Label: "adopted drift", Host: e.Host})
		if err != nil {
			return err
		}
		ref, err := e.Catalog.PutVersion(catalog.NewVersion{Key: item.Key, Kind: item.Kind, Name: item.Name, Tools: item.Tools, Files: files, Notes: notes, Origin: catalog.Origin{SourceID: src, Path: selected, Workspace: ws.Key}})
		if err != nil {
			return err
		}
		pl.placement.Placement.VersionID = ref.VersionID
		_, err = e.Catalog.SavePlacement(*pl.placement)
		return err
	}
	return e.finish(pl, req)
}
