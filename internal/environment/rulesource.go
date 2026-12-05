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
