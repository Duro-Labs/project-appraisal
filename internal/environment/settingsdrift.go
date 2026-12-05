package environment

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"

	"appraisal/internal/api"
	"appraisal/internal/catalog"
	"appraisal/internal/envfs"
)

func settingStatus(row catalog.SettingEntry) (string, string) {
	info, err := os.Lstat(row.Config)
	if errors.Is(err, fs.ErrNotExist) {
		return "missing", ""
	}
	if err != nil {
		return "unreadable", err.Error()
	}
	if !info.Mode().IsRegular() {
		return "unreadable", "not a regular file"
	}
	body, err := os.ReadFile(row.Config)
	if err != nil {
		return "unreadable", err.Error()
	}
	current, found, err := memberValue(body, row.Setting, row.Key)
	switch {
	case err != nil:
		return "unreadable", err.Error()
	case !found:
		return "missing", ""
	case compactValue(current) != compactValue([]byte(row.Value)):
		return "changed", string(current)
	case !bytes.Equal(current, []byte(row.Value)):
		return "reformatted", ""
	}
	return "", ""
}

func settingsDrift(rows []catalog.SettingEntry) []api.DriftFile {
	out := []api.DriftFile{}
	for _, row := range rows {
		if !row.Active {
			continue
		}
		if status, why := settingStatus(row); status != "" {
			detail := where(row)
			if why != "" {
				detail += " · " + why
			}
			out = append(out, api.DriftFile{Path: row.Config, Status: status, Detail: detail})
		}
	}
	slices.SortFunc(out, func(a, b api.DriftFile) int {
		if a.Path != b.Path {
			return strings.Compare(a.Path, b.Path)
		}
		return strings.Compare(a.Detail, b.Detail)
	})
	return out
}

func (e *Env) ExclusionDrift(x catalog.Exclusion) ([]api.DriftFile, error) {
	if x.State != "active" {
		return []api.DriftFile{}, nil
	}
	rows, err := e.Catalog.ExclusionSettings(x.ID)
	if err != nil {
		return nil, err
	}
	return settingsDrift(rows), nil
}

type settingsOwner struct {
	label     string
	ref       catalog.SettingOwnerRef
	rows      []catalog.SettingEntry
	save      func(rows []catalog.SettingEntry, active bool) error
	key       catalog.PlacementKey
	workspace int64
}

func (e *Env) settingsOwnerFor(req api.ActionRequest) (*settingsOwner, error) {
	if req.ItemID == 0 || req.WorkspaceID == 0 {
		return nil, badRequest("item and workspace are required")
	}
	item, err := e.Catalog.ItemInfo(req.ItemID)
	if err != nil {
		return nil, err
	}
	key := catalog.PlacementKey{ItemID: item.ID, WorkspaceID: req.WorkspaceID}
	if req.Kind == "exclusion" {
		x, err := e.Catalog.Exclusion(item.ID, req.WorkspaceID)
		if errors.Is(err, catalog.ErrNotFound) || err == nil && x.State != "active" {
			return nil, badRequest("%s is not excluded there", item.Name)
		}
		if err != nil {
			return nil, err
		}
		rows, err := e.Catalog.ExclusionSettings(x.ID)
		if err != nil {
			return nil, err
		}
		return &settingsOwner{label: item.Name + " excluded", ref: catalog.SettingOwnerRef{ExclusionID: x.ID}, rows: rows, key: key,
			save: func(rows []catalog.SettingEntry, active bool) error {
				if !active {
					x.State = "inactive"
				}
				excludes, err := e.Catalog.ExclusionExcludes(x.ID)
				if err != nil {
					return err
				}
				_, err = e.Catalog.SaveExclusion(catalog.ExclusionChange{Exclusion: x, Settings: rows, Excludes: excludes})
				return err
			}}, nil
	}
	p, err := e.Catalog.Placement(item.ID, req.WorkspaceID)
	if err != nil {
		return nil, err
	}
	rows, err := e.Catalog.SettingEntries(p.ID)
	if err != nil {
		return nil, err
	}
	return &settingsOwner{label: item.Name, ref: catalog.SettingOwnerRef{PlacementID: p.ID}, rows: rows, key: key,
		save: func(rows []catalog.SettingEntry, active bool) error {
			if !active {
				p.State = "inactive"
			}
			excludes, err := e.Catalog.Excludes(p.ID)
			if err != nil {
				return err
			}
			_, err = e.Catalog.SavePlacement(catalog.PlacementChange{Placement: p, Settings: rows, Excludes: excludes})
			return err
		}}, nil
}


// adoptSettingsDrift lets the file decide: a missing or changed member is no longer owned; a reformatted one is recorded as it is.
func (e *Env) adoptSettingsDrift(req api.ActionRequest) (api.ActionResult, error) {
	owner, err := e.settingsOwnerFor(req)
	if err != nil {
		return api.ActionResult{}, err
	}
	pl := &plan{action: req.Action, keys: []catalog.PlacementKey{owner.key}}
	var keep []catalog.SettingEntry
	for _, row := range owner.rows {
		if !row.Active {
			continue
		}
		status, why := settingStatus(row)
		switch status {
		case "":
			keep = append(keep, row)
		case "unreadable":
			pl.refused = fmt.Sprintf("%s is unreadable (%s): fix it first", row.Config, why)
			return e.finish(pl, req)
		case "reformatted":
			body, _ := os.ReadFile(row.Config)
			current, _, _ := memberValue(body, row.Setting, row.Key)
			row.Value = string(current)
			keep = append(keep, row)
			pl.ops = append(pl.ops, op{Kind: "adopt_setting", Path: row.Config, Detail: where(row) + " · recorded as written"})
		default:
			pl.ops = append(pl.ops, op{Kind: "adopt_setting", Path: row.Config, Detail: where(row) + " · " + status + ": no longer managed"})
		}
	}
	if len(pl.ops) == 0 {
		pl.refused = "no drift to adopt"
		return e.finish(pl, req)
	}
	if keep == nil {
		keep = []catalog.SettingEntry{}
	}
	pl.commit = func() error { return owner.save(keep, len(keep) > 0) }
	return e.finish(pl, req)
}

func (e *Env) revertSettingsDrift(req api.ActionRequest) (api.ActionResult, error) {
	owner, err := e.settingsOwnerFor(req)
	if err != nil {
		return api.ActionResult{}, err
	}
	pl := &plan{action: req.Action, keys: []catalog.PlacementKey{owner.key}}
	sp := newSettingsPlanner(e, pl, owner.label, owner.ref)
	rows := slices.Clone(owner.rows)
	changed := false
	for i := range rows {
		row := &rows[i]
		if !row.Active {
			continue
		}
		status, why := settingStatus(*row)
		if status == "" {
			continue
		}
		if status == "unreadable" {
			sp.refuse("%s is unreadable (%s): fix it first", row.Config, why)
			break
		}
		edit := sp.open(row.Config, row.Tool)
		if edit == nil {
			break
		}
		changed = true
		if status == "missing" {
			out, created, err := envfs.SetSettingMember(edit.cur, row.Setting, row.Key, []byte(row.Value))
			if err != nil {
				sp.refuse("%s: %v", row.Config, err)
				break
			}
			edit.cur = out
			if created != "" {
				row.Created = created
			}
			sp.pl.ops = append(sp.pl.ops, op{Kind: "insert_setting", Path: row.Config, Detail: where(*row) + " · written back"})
			continue
		}
		out, err := envfs.ReplaceSettingValue(edit.cur, row.Setting, row.Key, nil, []byte(row.Value))
		if err != nil {
			sp.refuse("%s: %v", row.Config, err)
			break
		}
		value, _, _ := memberValue(out, row.Setting, row.Key)
		edit.cur, row.Value = out, string(value)
		sp.pl.ops = append(sp.pl.ops, op{Kind: "replace_setting", Path: row.Config, Detail: where(*row) + " · written back"})
	}
	if sp.refused() {
		return e.finish(pl, req)
	}
	if !changed {
		pl.refused = "no drift to revert"
		return e.finish(pl, req)
	}
	sp.configOps()
	pl.commit = func() error { return owner.save(rows, true) }
	return e.finish(pl, req)
}

func (e *Env) settingPaths(placementID, exclusionID int64) ([]string, error) {
	var rows []catalog.SettingEntry
	var err error
	if exclusionID != 0 {
		rows, err = e.Catalog.ExclusionSettings(exclusionID)
	} else {
		rows, err = e.Catalog.SettingEntries(placementID)
	}
	if err != nil {
		return nil, err
	}
	paths := []string{}
	for _, row := range rows {
		if row.Active && !slices.Contains(paths, row.Config) {
			paths = append(paths, row.Config)
		}
	}
	slices.Sort(paths)
	return paths, nil
}

func (e *Env) exclusionView(x catalog.Exclusion) (api.Exclusion, error) {
	ws, err := e.Catalog.WorkspaceInfo(x.WorkspaceID)
	if err != nil {
		return api.Exclusion{}, err
	}
	paths, err := e.settingPaths(0, x.ID)
	if err != nil {
		return api.Exclusion{}, err
	}
	drift, err := e.ExclusionDrift(x)
	if err != nil {
		return api.Exclusion{}, err
	}
	state := x.State
	if state == "active" && len(drift) > 0 {
		state = "drift"
	}
	return api.Exclusion{WorkspaceID: ws.ID, Workspace: ws.Name, State: state, Tools: x.Tools, Paths: paths, Drift: drift}, nil
}

func (e *Env) itemExclusions(itemID int64) ([]api.Exclusion, error) {
	xs, err := e.Catalog.Exclusions(catalog.PlacementFilter{ItemID: itemID})
	if err != nil {
		return nil, err
	}
	out := []api.Exclusion{}
	for _, x := range xs {
		view, err := e.exclusionView(x)
		if err != nil {
			return nil, err
		}
		out = append(out, view)
	}
	return out, nil
}

func (e *Env) overlayExclusions(workspaceID int64, out []api.WorkspaceItem) ([]api.WorkspaceItem, error) {
	xs, err := e.Catalog.Exclusions(catalog.PlacementFilter{WorkspaceID: workspaceID, State: "active"})
	if err != nil {
		return nil, err
	}
	for _, x := range xs {
		view, err := e.exclusionView(x)
		if err != nil {
			return nil, err
		}
		index := slices.IndexFunc(out, func(row api.WorkspaceItem) bool { return row.ItemID == x.ItemID })
		if index < 0 {
			detail, err := e.Catalog.Item(x.ItemID)
			if err != nil {
				return nil, err
			}
			out = append(out, api.WorkspaceItem{ItemID: x.ItemID, Kind: detail.Item.Kind, Name: detail.Item.Name, Description: detail.Item.Description, Tools: detail.Item.Tools, Paths: []string{}})
			index = len(out) - 1
		}
		out[index].State, out[index].Paths, out[index].Exclusion = "excluded", view.Paths, &view
		if view.State == "drift" {
			out[index].State = "drift"
		}
	}
	return out, nil
}
