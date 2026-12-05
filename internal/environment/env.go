package environment

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"time"

	"appraisal/internal/api"
	"appraisal/internal/backup"
	"appraisal/internal/catalog"
	"appraisal/internal/locations"
)

var ErrBadRequest = errors.New("bad request")

type Env struct {
	Catalog      *catalog.Catalog
	Backups      backup.Store
	Table        locations.Table
	Homes        locations.Homes
	Host         string
	Git          func(dir string, args ...string) ([]byte, error)
	HermesSkills string
	mu           sync.Mutex
	opHook       func(i int, o op) error
	beforeApply  func() error
	lockWait     time.Duration
}

func badRequest(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrBadRequest, fmt.Sprintf(format, args...))
}

func (e *Env) git(dir string, args ...string) ([]byte, error) {
	if e.Git != nil {
		return e.Git(dir, args...)
	}
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0")
	return cmd.Output()
}

type options struct {
	overwriteDrift bool
	files          []catalog.File
}

func (e *Env) Activate(req api.ActionRequest) (api.ActionResult, error) {
	return e.activate(req, options{})
}

func (e *Env) Deactivate(req api.ActionRequest) (api.ActionResult, error) {
	return e.deactivate(req, options{})
}

func (e *Env) activate(req api.ActionRequest, opts options) (api.ActionResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if req.Action != api.ActionMakeGlobal && req.Action != api.ActionAddToProject {
		return api.ActionResult{}, badRequest("action %q does not activate", req.Action)
	}
	if req.ItemID == 0 {
		return api.ActionResult{}, badRequest("no ItemID")
	}
	item, err := e.Catalog.ItemInfo(req.ItemID)
	if err != nil {
		return api.ActionResult{}, fmt.Errorf("item %d: %w", req.ItemID, err)
	}
	var ws catalog.WorkspaceInfo
	if req.Action == api.ActionMakeGlobal {
		id, err := e.Catalog.GlobalWorkspace()
		if err != nil {
			return api.ActionResult{}, err
		}
		if ws, err = e.Catalog.WorkspaceInfo(id); err != nil {
			return api.ActionResult{}, err
		}
	} else {
		if req.WorkspaceID == 0 {
			return api.ActionResult{}, badRequest("add_to_project needs a WorkspaceID")
		}
		if ws, err = e.Catalog.WorkspaceInfo(req.WorkspaceID); err != nil {
			return api.ActionResult{}, fmt.Errorf("workspace %d: %w", req.WorkspaceID, err)
		}
		if ws.Global {
			return api.ActionResult{}, badRequest("add_to_project needs a project workspace, not Global")
		}
	}
	p, err := e.Catalog.Placement(item.ID, ws.ID)
	if err != nil && !errors.Is(err, catalog.ErrNotFound) {
		return api.ActionResult{}, err
	}
	p.ItemID, p.WorkspaceID = item.ID, ws.ID
	switch {
	case req.VersionID != 0:
		owner, err := e.Catalog.VersionOf(req.VersionID)
		if errors.Is(err, catalog.ErrNotFound) || (err == nil && owner != item.ID) {
			return api.ActionResult{}, badRequest("version %d is not a version of item %d", req.VersionID, item.ID)
		}
		if err != nil {
			return api.ActionResult{}, err
		}
		p.VersionID = req.VersionID
	case p.VersionID == 0:
		v, err := e.Catalog.LatestVersion(item.ID)
		if errors.Is(err, catalog.ErrNotFound) {
			return api.ActionResult{}, badRequest("item %d has no versions", item.ID)
		}
		if err != nil {
			return api.ActionResult{}, err
		}
		p.VersionID = v
	}
	switch {
	case len(req.Tools) > 0:
		p.Tools = req.Tools
	case len(p.Tools) == 0:
		p.Tools = item.Tools
	}
	if len(p.Tools) == 0 {
		return api.ActionResult{}, badRequest("no tools to project for")
	}
	p.State = "active"
	pl, err := e.placementPlan(req.Action, item, ws, p, true, opts)
	if err != nil {
		return api.ActionResult{}, err
	}
	return e.finish(pl, req)
}

func (e *Env) deactivate(req api.ActionRequest, opts options) (api.ActionResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if req.ItemID == 0 || req.WorkspaceID == 0 {
		return api.ActionResult{}, badRequest("deactivate needs ItemID and WorkspaceID")
	}
	item, err := e.Catalog.ItemInfo(req.ItemID)
	if err != nil {
		return api.ActionResult{}, fmt.Errorf("item %d: %w", req.ItemID, err)
	}
	ws, err := e.Catalog.WorkspaceInfo(req.WorkspaceID)
	if err != nil {
		return api.ActionResult{}, fmt.Errorf("workspace %d: %w", req.WorkspaceID, err)
	}
	p, err := e.Catalog.Placement(item.ID, ws.ID)
	if errors.Is(err, catalog.ErrNotFound) {
		return api.ActionResult{}, badRequest("%s is not placed in %s", item.Name, ws.Name)
	}
	if err != nil {
		return api.ActionResult{}, err
	}
	p.State = "inactive"
	pl, err := e.placementPlan(api.ActionDeactivate, item, ws, p, false, opts)
	if err != nil {
		return api.ActionResult{}, err
	}
	return e.finish(pl, req)
}
