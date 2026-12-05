package environment

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"appraisal/internal/api"
	"appraisal/internal/catalog"
	"appraisal/internal/ingest"
	"github.com/Duro-Labs/project-appraisal/agent-inventory/scan"
)

var errHookGone = errors.New("hook script is gone")

type sourceRead struct {
	Path      string
	State     string
	Err       string
	Files     []catalog.File
	Notes     []string
	Digest    string
	VersionID int64
}

func (e *Env) sourceStatus(item catalog.ItemInfo) (sourceRead, error) {
	path, err := e.Catalog.ItemSource(item.ID)
	if err != nil || path == "" {
		return sourceRead{}, err
	}
	out := sourceRead{Path: path}
	latest, err := e.Catalog.LatestVersion(item.ID)
	if err != nil {
		return out, err
	}
	previous, err := e.Catalog.VersionFiles(latest)
	if err != nil {
		return out, err
	}
	read := readSourceRoot
	switch item.Kind {
	case "hook":
		read = readHookSource
	case "rule":
		read = readRuleSource
	}
	files, notes, err := read(path, previous)
	if errors.Is(err, errSkillGone) || errors.Is(err, errHookGone) || errors.Is(err, errSectionGone) || errors.Is(err, fs.ErrNotExist) {
		out.State = "missing"
		return out, nil
	}
	if err != nil {
		out.State, out.Err = "unreadable", err.Error()
		return out, nil
	}
	out.Files, out.Notes, out.Digest = files, notes, catalog.Digest(files)
	out.VersionID, err = e.Catalog.VersionByDigest(item.ID, out.Digest)
	if errors.Is(err, catalog.ErrNotFound) {
		out.VersionID, err = 0, nil
	}
	if err != nil {
		return out, err
	}
	switch out.VersionID {
	case 0:
		out.State = "newer"
	case latest:
		out.State = "same"
	default:
		out.State = "older"
	}
	return out, nil
}

func readSourceRoot(path string, previous []catalog.File) ([]catalog.File, []string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, nil, err
	}
	return readRoot(resolved, previous)
}

func readHookSource(path string, previous []catalog.File) ([]catalog.File, []string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, errHookGone
	}
	name := filepath.Base(path)
	if len(previous) == 1 {
		name = previous[0].Path
	}
	f, err := ingest.DiskFile(name, path)
	if err != nil {
		return nil, nil, err
	}
	if f.Absent {
		return nil, nil, fmt.Errorf("%s is too large to store", path)
	}
	return []catalog.File{f}, nil, nil
}

func behind(src sourceRead, p catalog.Placement) bool {
	return src.State != "" && src.State != "missing" && src.State != "unreadable" && (src.VersionID == 0 || src.VersionID != p.VersionID)
}

type SourceUpdate struct {
	Item, Workspace string
	Result          api.ActionResult
}

func (e *Env) CatalogItems(filter catalog.ItemFilter) ([]api.CatalogItem, error) {
	items, err := e.Catalog.Items(filter)
	if err != nil {
		return nil, err
	}
	sourced, err := e.Catalog.SourcedItems()
	if err != nil {
		return nil, err
	}
	for i := range items {
		it := &items[i]
		var src sourceRead
		if sourced[it.ID] {
			if src, err = e.sourceStatus(catalog.ItemInfo{ID: it.ID, Key: it.Key, Kind: it.Kind, Name: it.Name, Tools: it.Tools}); err != nil {
				return nil, err
			}
			it.Source, it.SourceState, it.SourceError = src.Path, src.State, src.Err
		}
		placements, err := e.Catalog.Placements(catalog.PlacementFilter{ItemID: it.ID})
		if err != nil {
			return nil, err
		}
		it.Placements = []api.PlacementSummary{}
		for _, p := range placements {
			ws, err := e.Catalog.WorkspaceInfo(p.WorkspaceID)
			if err != nil {
				return nil, err
			}
			it.Placements = append(it.Placements, api.PlacementSummary{WorkspaceID: ws.ID, Workspace: ws.Name, State: p.State, Follow: !p.Pinned, Behind: behind(src, p)})
		}
	}
	return items, nil
}

func (e *Env) UpdateSources(dryRun bool) ([]SourceUpdate, error) {
	return e.updateSources(dryRun, "")
}

func (e *Env) updateSources(dryRun bool, kind string) ([]SourceUpdate, error) {
	type pending struct {
		item, workspace string
		req             api.ActionRequest
		refused         string
	}
	var todo []pending
	err := func() error {
		e.mu.Lock()
		defer e.mu.Unlock()
		placements, err := e.Catalog.Placements(catalog.PlacementFilter{})
		if err != nil {
			return err
		}
		sources := map[int64]sourceRead{}
		for _, p := range placements {
			if p.Pinned {
				continue
			}
			item, err := e.Catalog.ItemInfo(p.ItemID)
			if err != nil {
				return err
			}
			if kind != "" && item.Kind != kind {
				continue
			}
			src, ok := sources[item.ID]
			if !ok {
				if src, err = e.sourceStatus(item); err != nil {
					return err
				}
				sources[item.ID] = src
			}
			if !behind(src, p) && src.State != "unreadable" {
				continue
			}
			ws, err := e.Catalog.WorkspaceInfo(p.WorkspaceID)
			if err != nil {
				return err
			}
			t := pending{item: item.Name, workspace: ws.Name, req: api.ActionRequest{Action: api.ActionUpdateFromSource, ItemID: item.ID, WorkspaceID: ws.ID, DryRun: dryRun}}
			if src.State == "older" {
				t.refused = "edit location matches an earlier version; update this one by hand"
			}
			todo = append(todo, t)
		}
		return nil
	}()
	if err != nil {
		return nil, err
	}
	slices.SortFunc(todo, func(a, b pending) int {
		if c := strings.Compare(a.item, b.item); c != 0 {
			return c
		}
		return strings.Compare(a.workspace, b.workspace)
	})
	out := []SourceUpdate{}
	for _, t := range todo {
		if t.refused != "" {
			res := newResult(t.req)
			res.Refused = t.refused
			out = append(out, SourceUpdate{Item: t.item, Workspace: t.workspace, Result: res})
			continue
		}
		res, err := e.UpdateFromSource(t.req)
		if err != nil {
			return out, err
		}
		out = append(out, SourceUpdate{Item: t.item, Workspace: t.workspace, Result: res})
	}
	return out, nil
}

func newResult(req api.ActionRequest) api.ActionResult {
	return api.ActionResult{Action: req.Action, DryRun: req.DryRun, Changes: []api.Change{}, Warnings: []string{}, Backups: []string{}, Commands: []string{}}
}

func (e *Env) SetSource(req api.ActionRequest) (api.ActionResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	item, err := e.Catalog.ItemInfo(req.ItemID)
	if err != nil {
		return api.ActionResult{}, err
	}
	res := newResult(req)
	if item.Kind != "skill" && item.Kind != "hook" && item.Kind != "rule" {
		res.Refused = "edit locations for " + item.Kind + " items come in a later phase"
		return res, nil
	}
	if item.Kind == "rule" && req.Path != "" {
		return e.setRuleSource(req, item, res)
	}
	path := req.Path
	if path == "" {
		old, err := e.Catalog.ItemSource(item.ID)
		if err != nil {
			return api.ActionResult{}, err
		}
		if old == "" {
			res.Refused = "no edit location to clear"
			return res, nil
		}
		res.Changes = append(res.Changes, api.Change{Op: "clear_source", Path: old, Detail: "edit location of " + item.Name})
	} else {
		if !filepath.IsAbs(path) {
			return api.ActionResult{}, badRequest("edit location must be an absolute path")
		}
		path = filepath.Clean(path)
		projected, err := e.underProjection(path)
		if err != nil {
			return api.ActionResult{}, err
		}
		if projected {
			res.Refused = path + " is a projected copy; point at the folder you edit"
			return res, nil
		}
		if item.Kind == "skill" {
			if info, err := os.Stat(filepath.Join(path, "SKILL.md")); err != nil || !info.Mode().IsRegular() {
				res.Refused = path + " has no SKILL.md"
				return res, nil
			}
		} else {
			info, err := os.Stat(path)
			if errors.Is(err, fs.ErrNotExist) {
				res.Refused = path + " is missing"
				return res, nil
			}
			if err != nil {
				return api.ActionResult{}, err
			}
			if !info.Mode().IsRegular() || !scan.HookFile(filepath.Base(path)) {
				res.Refused = path + " is not a hook script"
				return res, nil
			}
		}
		res.Changes = append(res.Changes, api.Change{Op: "set_source", Path: path, Detail: "edit location of " + item.Name})
	}
	if req.DryRun {
		return res, nil
	}
	return res, e.Catalog.SetItemSource(item.ID, path)
}

func (e *Env) underProjection(path string) (bool, error) {
	roots, err := e.Catalog.ProjectionRoots()
	if err != nil {
		return false, err
	}
	candidates := []string{path}
	if resolved, err := filepath.EvalSymlinks(path); err == nil && resolved != path {
		candidates = append(candidates, resolved)
	}
	for _, root := range roots {
		variants := []string{root}
		if resolved, err := filepath.EvalSymlinks(root); err == nil && resolved != root {
			variants = append(variants, resolved)
		}
		for _, c := range candidates {
			for _, r := range variants {
				if c == r || strings.HasPrefix(c, r+string(filepath.Separator)) {
					return true, nil
				}
			}
		}
	}
	return false, nil
}

func (e *Env) FollowSource(req api.ActionRequest) (api.ActionResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	item, ws, p, err := e.placed(req)
	if err != nil {
		return api.ActionResult{}, err
	}
	res := newResult(req)
	if !p.Pinned {
		res.Refused = "already follows its edit location"
		return res, nil
	}
	res.Changes = append(res.Changes, api.Change{Op: "follow_source", Detail: item.Name + " in " + ws.Name + " follows its edit location"})
	if req.DryRun {
		return res, nil
	}
	projections, err := e.Catalog.Projections(p.ID)
	if err != nil {
		return api.ActionResult{}, err
	}
	excludes, err := e.Catalog.Excludes(p.ID)
	if err != nil {
		return api.ActionResult{}, err
	}
	p.Pinned = false
	_, err = e.Catalog.SavePlacement(catalog.PlacementChange{Placement: p, Projections: projections, Excludes: excludes})
	return res, err
}

func (e *Env) UpdateFromSource(req api.ActionRequest) (api.ActionResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	item, ws, p, err := e.placed(req)
	if err != nil {
		return api.ActionResult{}, err
	}
	src, err := e.sourceStatus(item)
	if err != nil {
		return api.ActionResult{}, err
	}
	switch {
	case src.State == "":
		return e.refuse(req, item.Name+" has no edit location")
	case src.State == "missing":
		if item.Kind == "hook" || item.Kind == "rule" {
			return e.refuse(req, "edit location "+src.Path+" is missing")
		}
		return e.refuse(req, "edit location "+src.Path+" has no SKILL.md")
	case src.State == "unreadable":
		return e.refuse(req, "edit location unreadable: "+src.Err)
	case !behind(src, p):
		return e.refuse(req, "already matches its edit location")
	}
	var pl *plan
	if p.State != "active" {
		projections, err := e.Catalog.Projections(p.ID)
		if err != nil {
			return api.ActionResult{}, err
		}
		excludes, err := e.Catalog.Excludes(p.ID)
		if err != nil {
			return api.ActionResult{}, err
		}
		pl = &plan{action: req.Action, keys: []catalog.PlacementKey{{ItemID: item.ID, WorkspaceID: ws.ID}}, placement: &catalog.PlacementChange{Placement: p, Projections: projections, Excludes: excludes}}
	} else {
		if item.Kind == "hook" {
			pl, err = e.hookSourcePlan(req.Action, item, ws, p, src)
		} else if item.Kind == "rule" {
			pl, err = e.placementPlan(req.Action, item, ws, p, true, options{files: src.Files})
		} else {
			pl, err = e.project(req.Action, item, ws, p, true, options{files: src.Files})
		}
		if err != nil {
			return api.ActionResult{}, err
		}
		if pl.refused != "" {
			return e.finish(pl, req)
		}
	}
	if src.State == "older" {
		pl.warnings = append(pl.warnings, fmt.Sprintf("moves %s in %s back to an earlier version", item.Name, ws.Name))
	}
	if p.State != "active" && src.VersionID != 0 {
		pl.ops = append(pl.ops, op{Kind: "use_version", Detail: fmt.Sprintf("use version %s of %s in %s", src.Digest[:8], item.Name, ws.Name)})
	}
	if src.VersionID == 0 {
		pl.ops = append([]op{{Kind: "save_version", Path: src.Path, Detail: fmt.Sprintf("save %s as a new version of %s", src.Path, item.Name)}}, pl.ops...)
	}
	pl.commit = func() error {
		versionID := src.VersionID
		if versionID == 0 {
			sourceID, err := e.Catalog.AddSource(catalog.Source{Kind: "edit", Label: "edit location", Host: e.Host})
			if err != nil {
				return err
			}
			ref, err := e.Catalog.PutVersion(catalog.NewVersion{Key: item.Key, Kind: item.Kind, Name: item.Name, Tools: item.Tools, Files: src.Files, Notes: src.Notes, Origin: catalog.Origin{SourceID: sourceID, Path: src.Path, Workspace: ws.Key}})
			if err != nil {
				return err
			}
			versionID = ref.VersionID
		}
		pl.placement.Placement.VersionID = versionID
		_, err := e.Catalog.SavePlacement(*pl.placement)
		return err
	}
	return e.finish(pl, req)
}
