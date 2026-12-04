package environment

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"appraisal/internal/api"
	"appraisal/internal/catalog"
)

type sourceRead struct {
	Path      string
	State     string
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
	files, notes, err := readRoot(path, previous)
	if errors.Is(err, errSkillGone) || errors.Is(err, fs.ErrNotExist) {
		out.State = "missing"
		return out, nil
	}
	if err != nil {
		return out, err
	}
	out.Files, out.Notes, out.Digest = files, notes, catalog.Digest(files)
	out.VersionID, err = e.Catalog.VersionByDigest(item.ID, out.Digest)
	if errors.Is(err, catalog.ErrNotFound) {
		out.VersionID, err = 0, nil
	}
	if err != nil {
		return out, err
	}
	out.State = "newer"
	if out.VersionID == latest {
		out.State = "same"
	}
	return out, nil
}

func behind(src sourceRead, p catalog.Placement) bool {
	return src.State != "" && src.State != "missing" && (src.VersionID == 0 || src.VersionID != p.VersionID)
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
	if item.Kind != "skill" {
		res.Refused = "edit locations for " + item.Kind + " items come in a later phase"
		return res, nil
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
		projected, err := e.Catalog.UnderProjection(path)
		if err != nil {
			return api.ActionResult{}, err
		}
		if projected {
			res.Refused = path + " is a projected copy; point at the folder you edit"
			return res, nil
		}
		if info, err := os.Stat(filepath.Join(path, "SKILL.md")); err != nil || !info.Mode().IsRegular() {
			res.Refused = path + " has no SKILL.md"
			return res, nil
		}
		res.Changes = append(res.Changes, api.Change{Op: "set_source", Path: path, Detail: "edit location of " + item.Name})
	}
	if req.DryRun {
		return res, nil
	}
	return res, e.Catalog.SetItemSource(item.ID, path)
}

func (e *Env) FollowSource(req api.ActionRequest) (api.ActionResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	item, ws, p, err := e.placed(req)
	if err != nil {
		return api.ActionResult{}, err
	}
	res := newResult(req)
	if p.Follow {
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
	p.Follow = true
	_, err = e.Catalog.SavePlacement(catalog.PlacementChange{Placement: p, Projections: projections, Excludes: excludes})
	return res, err
}

func (e *Env) UpdateFromSource(req api.ActionRequest) (api.ActionResult, error) {
	return api.ActionResult{}, badRequest("update_from_source is not implemented")
}
