package environment

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"appraisal/internal/api"
	"appraisal/internal/catalog"
	"appraisal/internal/envfs"
)

func (e *Env) takeOverPlugins(req api.ActionRequest) (api.ActionResult, error) {
	if req.WorkspaceID == 0 {
		return api.ActionResult{}, badRequest("take_over needs WorkspaceID")
	}
	ws, err := e.Catalog.WorkspaceInfo(req.WorkspaceID)
	if err != nil {
		return api.ActionResult{}, err
	}
	pl := &plan{action: api.ActionTakeOver, workspaces: []int64{ws.ID}}
	if !ws.Global {
		pl.refused = "only Global plugins can be taken over in this phase"
		return e.finish(pl, req)
	}
	sp := newSettingsPlanner(e, pl, "take over plugins", catalog.SettingOwnerRef{})
	type claim struct {
		placement catalog.Placement
		rows      []catalog.SettingEntry
	}
	claims := map[int64]*claim{}
	var order []int64
	for _, name := range []string{"settings.json", localSettings} {
		path := filepath.Join(e.Homes.Claude, name)
		if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return api.ActionResult{}, err
		}
		edit := sp.open(path, "Claude")
		if edit == nil || edit.cur == nil {
			continue
		}
		members, _ := envfs.ListSettingMembers(edit.cur, "enabledPlugins")
		for _, m := range members {
			if _, err := e.Catalog.SettingOwner(path, "enabledPlugins", m.Key); err == nil {
				continue
			} else if !errors.Is(err, catalog.ErrNotFound) {
				return api.ActionResult{}, err
			}
			if compactValue(m.Value) != "true" {
				pl.warnings = append(pl.warnings, fmt.Sprintf("%s sets %s to %s; left in place", path, m.Key, m.Value))
				continue
			}
			id, err := e.Catalog.ItemIDByKey("plugin:" + m.Key)
			if errors.Is(err, catalog.ErrNotFound) || err == nil && !installedPlugin(e.Homes.Claude, m.Key) {
				sp.refuse("%s enables %s, which is not an installed catalog plugin: run appraisal catalog scan first", path, m.Key)
				continue
			}
			if err != nil {
				return api.ActionResult{}, err
			}
			c := claims[id]
			if c == nil {
				p, err := e.Catalog.Placement(id, ws.ID)
				if err != nil && !errors.Is(err, catalog.ErrNotFound) {
					return api.ActionResult{}, err
				}
				if p.ID != 0 {
					c = &claim{placement: p}
					rows, err := e.Catalog.SettingEntries(p.ID)
					if err != nil {
						return api.ActionResult{}, err
					}
					for _, r := range rows {
						if r.Active {
							c.rows = append(c.rows, r)
						}
					}
				} else {
					version, err := e.Catalog.LatestVersion(id)
					if err != nil {
						return api.ActionResult{}, err
					}
					c = &claim{placement: catalog.Placement{ItemID: id, WorkspaceID: ws.ID, VersionID: version}}
				}
				c.placement.State, c.placement.Tools = "active", []string{"Claude"}
				claims[id] = c
				order = append(order, id)
			}
			row := catalog.SettingEntry{Tool: "Claude", Config: path, Setting: "enabledPlugins", Key: m.Key, Value: string(m.Value), Active: true}
			c.rows = append(c.rows, row)
			pl.ops = append(pl.ops, op{Kind: "claim_setting", Path: path, Detail: where(row) + " (claimed in place)"})
			pl.keys = append(pl.keys, catalog.PlacementKey{ItemID: id, WorkspaceID: ws.ID})
		}
	}
	if sp.refused() {
		return e.finish(pl, req)
	}
	if len(order) == 0 {
		pl.refused = "no unmanaged plugin switches to take over"
		return e.finish(pl, req)
	}
	slices.Sort(order)
	pl.commit = func() error {
		for _, id := range order {
			c := claims[id]
			excludes := []catalog.Exclude{}
			if c.placement.ID != 0 {
				var err error
				if excludes, err = e.Catalog.Excludes(c.placement.ID); err != nil {
					return err
				}
			}
			if _, err := e.Catalog.SavePlacement(catalog.PlacementChange{Placement: c.placement, Settings: c.rows, Excludes: excludes}); err != nil {
				return err
			}
		}
		return e.Catalog.SetTakeover(catalog.Takeover{WorkspaceID: ws.ID, Kind: "plugin", At: time.Now().Unix()})
	}
	return e.finish(pl, req)
}
