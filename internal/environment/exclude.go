package environment

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"appraisal/internal/api"
	"appraisal/internal/catalog"
)

func (e *Env) excludedHere(item catalog.ItemInfo, ws catalog.WorkspaceInfo) (string, error) {
	x, err := e.Catalog.Exclusion(item.ID, ws.ID)
	if errors.Is(err, catalog.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if x.State == "active" {
		return fmt.Sprintf("%s is excluded from %s: undo the exclusion first", item.Name, ws.Name), nil
	}
	return "", nil
}

func (e *Env) Exclude(req api.ActionRequest) (api.ActionResult, error) {
	return e.exclusion(req, true)
}

func (e *Env) Unexclude(req api.ActionRequest) (api.ActionResult, error) {
	return e.exclusion(req, false)
}

func (e *Env) exclusion(req api.ActionRequest, exclude bool) (api.ActionResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if req.ItemID == 0 || req.WorkspaceID == 0 {
		return api.ActionResult{}, badRequest("%s needs ItemID and WorkspaceID", req.Action)
	}
	item, err := e.Catalog.ItemInfo(req.ItemID)
	if err != nil {
		return api.ActionResult{}, fmt.Errorf("item %d: %w", req.ItemID, err)
	}
	ws, err := e.Catalog.WorkspaceInfo(req.WorkspaceID)
	if err != nil {
		return api.ActionResult{}, fmt.Errorf("workspace %d: %w", req.WorkspaceID, err)
	}
	if ws.Global {
		return api.ActionResult{}, badRequest("%s", reasonPerProject)
	}
	pl, err := e.exclusionPlan(req, item, ws, exclude)
	if err != nil {
		return api.ActionResult{}, err
	}
	return e.finish(pl, req)
}

func (e *Env) exclusionPlan(req api.ActionRequest, item catalog.ItemInfo, ws catalog.WorkspaceInfo, exclude bool) (*plan, error) {
	action := api.ActionExclude
	if !exclude {
		action = api.ActionUnexclude
	}
	pl := &plan{action: action, keys: []catalog.PlacementKey{{ItemID: item.ID, WorkspaceID: ws.ID}}}
	x, err := e.Catalog.Exclusion(item.ID, ws.ID)
	if err != nil && !errors.Is(err, catalog.ErrNotFound) {
		return nil, err
	}
	x.ItemID, x.WorkspaceID = item.ID, ws.ID
	sp := newSettingsPlanner(e, pl, item.Name+" excluded", catalog.SettingOwnerRef{ExclusionID: x.ID})
	var mine []catalog.SettingEntry
	var excludes []catalog.Exclude
	if x.ID != 0 {
		if mine, err = e.Catalog.ExclusionSettings(x.ID); err != nil {
			return nil, err
		}
		if excludes, err = e.Catalog.ExclusionExcludes(x.ID); err != nil {
			return nil, err
		}
	}
	if !exclude && x.ID == 0 {
		pl.refused = fmt.Sprintf("%s is not excluded from %s", item.Name, ws.Name)
		return pl, nil
	}
	var targets []settingsTarget
	var want func(settingsTarget) catalog.SettingEntry
	if exclude {
		x.State = "active"
		if want, err = e.exclusionMember(sp, req, item, ws, &x); err != nil || sp.refused() {
			return pl, err
		}
		if targets, err = sp.projectTargets(ws); err != nil {
			return nil, err
		}
	} else {
		x.State = "inactive"
	}
	rows, err := sp.sync(mine, targets, exclude, want)
	if err != nil {
		return nil, err
	}
	if sp.refused() {
		return pl, nil
	}
	sp.configOps()
	excl, err := sp.excludes(targets, rows, excludes)
	if err != nil {
		return nil, err
	}
	if rows == nil {
		rows = []catalog.SettingEntry{}
	}
	change := catalog.ExclusionChange{Exclusion: x, Settings: rows, Excludes: excl}
	pl.commit = func() error {
		_, err := e.Catalog.SaveExclusion(change)
		return err
	}
	return pl, nil
}

// exclusionMember checks that item can be excluded from ws and returns the member each target gets.
func (e *Env) exclusionMember(sp *settingsPlanner, req api.ActionRequest, item catalog.ItemInfo, ws catalog.WorkspaceInfo, x *catalog.Exclusion) (func(settingsTarget) catalog.SettingEntry, error) {
	global, err := e.Catalog.GlobalWorkspace()
	if err != nil {
		return nil, err
	}
	g, err := e.Catalog.Placement(item.ID, global)
	if errors.Is(err, catalog.ErrNotFound) || err == nil && g.State != "active" {
		sp.refuse("%s is not active in Global: nothing to exclude", item.Name)
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if p, err := e.Catalog.Placement(item.ID, ws.ID); err == nil && p.State == "active" {
		sp.refuse("%s is placed in %s: deactivate it there first", item.Name, ws.Name)
	} else if err != nil && !errors.Is(err, catalog.ErrNotFound) {
		return nil, err
	}
	x.Tools = req.Tools
	if len(x.Tools) == 0 {
		for _, tool := range g.Tools {
			if capability(tool, item.Kind, "project", "exclude").Supported {
				x.Tools = append(x.Tools, tool)
			}
		}
		if len(x.Tools) == 0 {
			x.Tools = g.Tools
		}
	}
	var reasons []string
	setting := ""
	for _, tool := range x.Tools {
		c := capability(tool, item.Kind, "project", "exclude")
		if !c.Supported {
			reasons = append(reasons, tool+": "+c.Reason)
			continue
		}
		setting = c.Setting
	}
	if len(reasons) > 0 {
		sp.refuse("cannot exclude %s for %s", item.Name, strings.Join(reasons, "; "))
		return nil, nil
	}
	key, value := item.Name, ""
	switch setting {
	case "enabledPlugins":
		value = "false"
	case "skillOverrides":
		value = `"off"`
		for _, path := range ws.Paths {
			if _, err := os.Lstat(filepath.Join(path, ".claude", "skills", item.Name)); err == nil {
				sp.refuse("%s has its own skill %s; skillOverrides would hide it too", path, item.Name)
			}
		}
	case "claudeMdExcludes":
		file, why, err := e.ruleFile(g)
		if err != nil {
			return nil, err
		}
		if why != "" {
			sp.refuse("%s", why)
		}
		key = file
	default:
		sp.refuse("cannot exclude %s: no tool selected", item.Name)
	}
	return func(t settingsTarget) catalog.SettingEntry {
		return catalog.SettingEntry{Tool: "Claude", Config: t.path, Setting: setting, Key: key, Value: value}
	}, nil
}

// ruleFile is the Claude rule file a Global rule placement owns on its own; Claude excludes files, not blocks.
func (e *Env) ruleFile(g catalog.Placement) (string, string, error) {
	rows, err := e.Catalog.RuleBlocks(g.ID)
	if err != nil {
		return "", "", err
	}
	var files []string
	for _, r := range rows {
		if r.Active && slices.Contains(r.Tools, "Claude") && strings.HasPrefix(r.Target, e.Homes.Claude+string(filepath.Separator)) {
			files = append(files, r.Target)
		}
	}
	if len(files) != 1 || files[0] == filepath.Join(e.Homes.Claude, "CLAUDE.md") {
		return "", "this rule does not own a Claude rule file of its own; Claude can only exclude whole files", nil
	}
	for _, r := range rows {
		if r.Active && r.Target == files[0] && r.Created != "file" {
			return "", files[0] + " holds more than this rule; Claude can only exclude whole files", nil
		}
	}
	return files[0], "", nil
}
