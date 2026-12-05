package environment

import (
	"errors"
	"fmt"
	"os"

	"appraisal/internal/api"
	"appraisal/internal/catalog"
	"appraisal/internal/suggest"
)

var ErrSuggestGlobal = errors.New("suggestions are for project workspaces")

func (e *Env) Suggestions(wsID int64, tagsFile string) (api.Suggestions, error) {
	global, err := e.Catalog.GlobalWorkspace()
	if err != nil {
		return api.Suggestions{}, err
	}
	if wsID == global {
		return api.Suggestions{}, ErrSuggestGlobal
	}
	paths, err := e.Catalog.WorkspacePaths(wsID)
	if err != nil {
		return api.Suggestions{}, err
	}
	folder := ""
	for _, p := range paths {
		if fi, err := os.Stat(p); err == nil && fi.IsDir() {
			folder = p
			break
		}
	}
	if folder == "" {
		return api.Suggestions{}, fmt.Errorf("workspace %d has no folder on this machine", wsID)
	}
	items, err := e.SuggestItems(wsID)
	if err != nil {
		return api.Suggestions{}, err
	}
	tags, err := suggest.ReadTags(tagsFile)
	if err != nil {
		return api.Suggestions{}, err
	}
	out := api.Suggestions{Folder: folder, Facts: suggest.Normalize(suggest.Facts(folder)), Untagged: len(suggest.Untagged(items, tags)), Picks: []api.SuggestPick{}}
	if out.Facts == nil {
		out.Facts = []string{}
	}
	for _, p := range suggest.Match(items, tags, out.Facts) {
		id, err := e.Catalog.ItemIDByKey(p.Key)
		if err != nil {
			return api.Suggestions{}, err
		}
		info, err := e.Catalog.ItemInfo(id)
		if err != nil {
			return api.Suggestions{}, err
		}
		out.Picks = append(out.Picks, api.SuggestPick{ItemID: id, Kind: p.Kind, Name: p.ID, Description: p.Description, Group: p.Group, Tools: info.Tools, Extra: p.Extra, Placed: p.Placed})
	}
	return out, nil
}

func (e *Env) SuggestItems(wsID int64) ([]suggest.Item, error) {
	placed := map[int64]bool{}
	global, err := e.Catalog.GlobalWorkspace()
	if err != nil {
		return nil, err
	}
	rows, err := e.WorkspaceItems(global)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if r.State != "active" || r.PlacementID == 0 {
			continue
		}
		if wsID != 0 {
			x, err := e.Catalog.Exclusion(r.ItemID, wsID)
			if err != nil && !errors.Is(err, catalog.ErrNotFound) {
				return nil, err
			}
			if x.State == "active" {
				continue
			}
		}
		placed[r.ItemID] = true
	}
	if wsID != 0 {
		rows, err := e.WorkspaceItems(wsID)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			if r.State == "active" && r.PlacementID != 0 {
				placed[r.ItemID] = true
			}
		}
	}
	var out []suggest.Item
	for _, kind := range []string{"skill", "rule"} {
		list, err := e.Catalog.Items(catalog.ItemFilter{Kind: kind})
		if err != nil {
			return nil, err
		}
		for _, it := range list {
			id := suggest.LegacyID(it.Kind, it.Key, it.Name)
			if id == "" || (kind == "skill" && it.Key != "skill:"+it.Name) {
				continue
			}
			out = append(out, suggest.Item{Kind: kind, Key: it.Key, ID: id, Description: it.Description, Placed: placed[it.ID]})
		}
	}
	return out, nil
}
