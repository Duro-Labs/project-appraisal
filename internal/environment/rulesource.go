package environment

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"appraisal/internal/api"
	"appraisal/internal/catalog"
	"appraisal/internal/ingest"
)

var errSectionGone = errors.New("section is gone")

func splitSectionLoc(loc string) (string, string) {
	i := strings.LastIndex(loc, "#")
	if i < 0 || i < strings.LastIndex(loc, "/") {
		return loc, ""
	}
	return loc[:i], loc[i+1:]
}

func readRuleFile(path string) ([]byte, uint32, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, 0, err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return nil, 0, err
	}
	if !info.Mode().IsRegular() {
		return nil, 0, fmt.Errorf("%s is not a file", path)
	}
	if info.Size() > ingest.MaxBlob {
		return nil, 0, fmt.Errorf("%s is too large to store", path)
	}
	body, err := os.ReadFile(resolved)
	return body, uint32(info.Mode().Perm()), err
}

func readRuleSource(loc string, previous []catalog.File) ([]catalog.File, []string, error) {
	path, slug := splitSectionLoc(loc)
	body, mode, err := readRuleFile(path)
	if err != nil {
		return nil, nil, err
	}
	name := filepath.Base(path)
	if slug != "" {
		_, slugs, bodies := ingest.Sections(body)
		i := slices.Index(slugs, slug)
		if i < 0 {
			return nil, nil, errSectionGone
		}
		name, body = slug+".md", bodies[i]
	}
	if len(previous) == 1 {
		name = previous[0].Path
	}
	return []catalog.File{{Path: name, Mode: mode, Content: body}}, nil, nil
}

func (e *Env) ruleTargetFiles() []string {
	return []string{filepath.Join(e.Homes.Claude, "CLAUDE.md"), filepath.Join(e.Homes.Codex, "AGENTS.md")}
}

func (e *Env) isRuleTarget(path string) bool {
	resolved, _ := filepath.EvalSymlinks(path)
	if filepath.Dir(filepath.Clean(path)) == filepath.Join(e.Homes.Claude, "rules") {
		return true
	}
	for _, t := range e.ruleTargetFiles() {
		rt, _ := filepath.EvalSymlinks(t)
		if path == t || (resolved != "" && resolved == rt) {
			return true
		}
	}
	return false
}

func (e *Env) ruleSourceRefusal(item catalog.ItemInfo, loc string) (string, string, error) {
	path, slug := splitSectionLoc(loc)
	if !filepath.IsAbs(path) {
		return "", "", badRequest("edit location must be an absolute path")
	}
	path = filepath.Clean(path)
	sectioned := strings.Contains(item.Name, "#")
	if slug != "" {
		loc = path + "#" + slug
	} else {
		loc = path
	}
	projected, err := e.underProjection(path)
	if err != nil {
		return "", "", err
	}
	switch {
	case projected:
		return loc, path + " is a projected copy; point at the file you edit", nil
	case e.isRuleTarget(path):
		return loc, path + " is the file the catalog writes; point at the file you edit", nil
	case sectioned && slug == "":
		return loc, "name one section: " + path + "#<section>", nil
	case !sectioned && slug != "":
		return loc, item.Name + " is a whole file; drop #" + slug, nil
	}
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return loc, path + " is missing", nil
	}
	if err != nil {
		return "", "", err
	}
	if !info.Mode().IsRegular() {
		return loc, path + " is not a file", nil
	}
	if slug != "" {
		if _, _, err := readRuleSource(loc, nil); errors.Is(err, errSectionGone) {
			return loc, fmt.Sprintf("no section %q in %s", slug, path), nil
		} else if err != nil {
			return loc, err.Error(), nil
		}
	}
	return loc, "", nil
}

func (e *Env) setRuleSource(req api.ActionRequest, item catalog.ItemInfo, res api.ActionResult) (api.ActionResult, error) {
	loc, why, err := e.ruleSourceRefusal(item, req.Path)
	if err != nil {
		return api.ActionResult{}, err
	}
	if why != "" {
		res.Refused = why
		return res, nil
	}
	res.Changes = append(res.Changes, api.Change{Op: "set_source", Path: loc, Detail: "edit location of " + item.Name})
	if req.DryRun {
		return res, nil
	}
	return res, e.Catalog.SetItemSource(item.ID, loc)
}

type ruleSectionFile struct {
	items map[string]int64
	tools []string
}

// UpdateRules adds new sections of followed rule files as Global items, deactivates sections that are gone, then updates every rule behind its edit location.
func (e *Env) UpdateRules(dryRun bool) ([]SourceUpdate, error) {
	files, global, err := e.followedSectionFiles()
	if err != nil {
		return nil, err
	}
	out := []SourceUpdate{}
	for _, path := range slices.Sorted(maps.Keys(files)) {
		f := files[path]
		body, mode, err := readRuleFile(path)
		if err != nil {
			res := newResult(api.ActionRequest{Action: api.ActionUpdateFromSource, DryRun: dryRun})
			res.Refused = fmt.Sprintf("%s is unreadable: %v", path, err)
			out = append(out, SourceUpdate{Item: filepath.Base(path), Workspace: "Global", Result: res})
			continue
		}
		keys := ingest.RuleKeys(filepath.Base(path), body, mode)
		present := map[string]bool{}
		for _, k := range keys {
			present[k.Slug] = true
			if _, known := f.items[k.Slug]; known {
				continue
			}
			u, err := e.addRuleSection(path, k, f.tools, global, dryRun)
			if err != nil {
				return out, err
			}
			out = append(out, u)
		}
		for _, slug := range slices.Sorted(maps.Keys(f.items)) {
			if present[slug] {
				continue
			}
			item, err := e.Catalog.ItemInfo(f.items[slug])
			if err != nil {
				return out, err
			}
			res, err := e.Deactivate(api.ActionRequest{Action: api.ActionDeactivate, ItemID: item.ID, WorkspaceID: global, DryRun: dryRun})
			if err != nil {
				return out, err
			}
			out = append(out, SourceUpdate{Item: item.Name, Workspace: "Global", Result: res})
		}
	}
	updates, err := e.updateSources(dryRun, "rule")
	return append(out, updates...), err
}

func (e *Env) followedSectionFiles() (map[string]*ruleSectionFile, int64, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	global, err := e.Catalog.GlobalWorkspace()
	if err != nil {
		return nil, 0, err
	}
	placements, err := e.Catalog.Placements(catalog.PlacementFilter{WorkspaceID: global, State: "active"})
	if err != nil {
		return nil, 0, err
	}
	files := map[string]*ruleSectionFile{}
	for _, p := range placements {
		item, err := e.Catalog.ItemInfo(p.ItemID)
		if err != nil {
			return nil, 0, err
		}
		if item.Kind != "rule" {
			continue
		}
		loc, err := e.Catalog.ItemSource(item.ID)
		if err != nil {
			return nil, 0, err
		}
		path, slug := splitSectionLoc(loc)
		if slug == "" {
			continue
		}
		f := files[path]
		if f == nil {
			f = &ruleSectionFile{items: map[string]int64{}}
			files[path] = f
		}
		f.items[slug] = item.ID
		for _, tool := range p.Tools {
			if !slices.Contains(f.tools, tool) {
				f.tools = append(f.tools, tool)
			}
		}
	}
	return files, global, nil
}

func (e *Env) addRuleSection(path string, k ingest.RuleKey, tools []string, global int64, dryRun bool) (SourceUpdate, error) {
	loc := path + "#" + k.Slug
	if dryRun {
		res := newResult(api.ActionRequest{Action: api.ActionMakeGlobal, DryRun: true})
		res.Changes = []api.Change{{Op: "save_version", Path: loc, Detail: "new section " + k.Name + ", made global for " + strings.Join(tools, " + ")}}
		return SourceUpdate{Item: k.Name, Workspace: "Global", Result: res}, nil
	}
	sourceID, err := e.Catalog.AddSource(catalog.Source{Kind: "edit", Label: "edit location", Host: e.Host})
	if err != nil {
		return SourceUpdate{}, err
	}
	ref, err := e.Catalog.PutVersion(catalog.NewVersion{Key: k.Key, Kind: "rule", Name: k.Name, Tools: tools, Files: []catalog.File{k.File},
		Origin: catalog.Origin{SourceID: sourceID, Path: loc, Workspace: "global"}})
	if err != nil {
		return SourceUpdate{}, err
	}
	if err := e.Catalog.SetItemSource(ref.ItemID, loc); err != nil {
		return SourceUpdate{}, err
	}
	res, err := e.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID, Tools: tools})
	return SourceUpdate{Item: k.Name, Workspace: "Global", Result: res}, err
}
