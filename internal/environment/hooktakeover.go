package environment

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"appraisal/internal/api"
	"appraisal/internal/catalog"
	"appraisal/internal/envfs"
)

type hookClaim struct {
	item       catalog.ItemInfo
	placement  catalog.Placement
	rows       []catalog.ConfigEntry
	firstEntry catalog.ConfigEntry
	source     string
	files      []catalog.File
	version    int64
	save       bool
}

func (e *Env) takeOverHooks(req api.ActionRequest) (api.ActionResult, error) {
	if req.WorkspaceID == 0 {
		return api.ActionResult{}, badRequest("take_over needs WorkspaceID")
	}
	ws, err := e.Catalog.WorkspaceInfo(req.WorkspaceID)
	if err != nil {
		return api.ActionResult{}, err
	}
	pl := &plan{action: api.ActionTakeOver, workspaces: []int64{ws.ID}}
	if !ws.Global {
		pl.refused = "only Global hooks can be taken over in this phase"
		return e.finish(pl, req)
	}
	pr := &hookPlanner{e: e, ws: ws, edits: map[string]*configEdit{}, pl: pl}
	claims := map[int64]*hookClaim{}
	var claimOps, sourceOps, removeOps []op
	targets := []hookTarget{
		{tool: "Claude", path: filepath.Join(e.Homes.Claude, "settings.json"), schema: envfs.HooksNested},
		{tool: "Claude", path: filepath.Join(e.Homes.Claude, "settings.local.json"), schema: envfs.HooksNested},
		{tool: "Codex", path: filepath.Join(e.Homes.Codex, "hooks.json"), schema: envfs.HooksNested},
	}
	for _, target := range targets {
		if _, err := os.Lstat(target.path); errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return api.ActionResult{}, err
		}
		edit := pr.open(target)
		if edit == nil {
			pl.refused = strings.Join(pr.refusals, "; ")
			return e.finish(pl, req)
		}
		entries, err := envfs.ListHookEntries(edit.before, edit.schema)
		if err != nil {
			return api.ActionResult{}, err
		}
		for _, at := range entries {
			entry := string(at.Bytes)
			if _, err := e.Catalog.EntryOwner(target.path, at.Event, at.Matcher, entry); err == nil {
				continue
			} else if !errors.Is(err, catalog.ErrNotFound) {
				return api.ActionResult{}, err
			}
			itemID, err := e.Catalog.HookBindingItem(target.tool, target.path, at.Event, at.Matcher, entry)
			if err == nil {
				claim := claims[itemID]
				if claim == nil {
					item, err := e.Catalog.ItemInfo(itemID)
					if err != nil {
						return api.ActionResult{}, err
					}
					placement, err := e.Catalog.Placement(itemID, ws.ID)
					if err != nil && !errors.Is(err, catalog.ErrNotFound) {
						return api.ActionResult{}, err
					}
					if errors.Is(err, catalog.ErrNotFound) {
						placement = catalog.Placement{ItemID: itemID, WorkspaceID: ws.ID}
					}
					rows := []catalog.ConfigEntry{}
					if placement.ID != 0 {
						rows, err = e.Catalog.ConfigEntries(placement.ID)
						if err != nil {
							return api.ActionResult{}, err
						}
					}
					claim = &hookClaim{item: item, placement: placement, rows: rows}
					claims[itemID] = claim
				}
				row := catalog.ConfigEntry{Tool: target.tool, Config: target.path, Event: at.Event, Matcher: at.Matcher, Entry: entry, Active: true}
				claim.rows = append(claim.rows, row)
				if claim.firstEntry.Config == "" {
					claim.firstEntry = row
				}
				if !slices.Contains(claim.placement.Tools, target.tool) {
					claim.placement.Tools = append(claim.placement.Tools, target.tool)
				}
				claim.placement.State = "active"
				claimOps = append(claimOps, op{Kind: "claim_entry", Path: target.path, Detail: envfs.HookWhere(at.Event, at.Matcher) + " · " + claim.item.Name + " (claimed in place)"})
				continue
			}
			if !errors.Is(err, catalog.ErrNotFound) {
				return api.ActionResult{}, err
			}
			scripts := scriptTokens(at.Command)
			if len(scripts) > 0 {
				pl.refused = fmt.Sprintf("%s %s runs %s, which is not in the catalog: run appraisal catalog scan first", target.path, envfs.HookWhere(at.Event, at.Matcher), scripts[0])
				return e.finish(pl, req)
			}
			edit.cur, err = envfs.RemoveHookEntry(edit.cur, edit.schema, at.Event, at.Matcher, at.Bytes, "event")
			if err != nil {
				pl.refused = fmt.Sprintf("%s: %v", target.path, err)
				return e.finish(pl, req)
			}
			removeOps = append(removeOps, op{Kind: "remove_entry", Path: target.path, Detail: envfs.HookWhere(at.Event, at.Matcher) + " · " + at.Command + ": no catalog item"})
		}
	}
	cursor := filepath.Join(e.Homes.Cursor, "hooks.json")
	if body, err := os.ReadFile(cursor); err == nil {
		if entries, err := envfs.ListHookEntries(body, envfs.HooksFlat); err == nil && len(entries) > 0 {
			pl.warnings = append(pl.warnings, "Cursor hook entries in "+cursor+" are not managed yet; left in place")
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return api.ActionResult{}, err
	}
	if len(claimOps) == 0 && len(removeOps) == 0 {
		pl.refused = "no unmanaged hook entries to take over"
		return e.finish(pl, req)
	}
	ids := make([]int64, 0, len(claims))
	for id := range claims {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		claim := claims[id]
		slices.Sort(claim.placement.Tools)
		pl.keys = append(pl.keys, catalog.PlacementKey{ItemID: id, WorkspaceID: ws.ID})
		path, err := e.Catalog.ItemSource(id)
		if err != nil {
			return api.ActionResult{}, err
		}
		firstScript := scriptTokens(commandOf(claim.firstEntry.Entry))
		if path == "" {
			if len(firstScript) == 0 {
				pl.refused = claim.item.Name + " has no script to use as an edit location"
				return e.finish(pl, req)
			}
			path = firstScript[0]
			pl.sourceIDs = append(pl.sourceIDs, id)
			sourceOps = append(sourceOps, op{Kind: "set_source", Path: path, Detail: "edit location of " + claim.item.Name})
		} else if len(firstScript) > 0 {
			firstReal, firstErr := filepath.EvalSymlinks(firstScript[0])
			pathReal, pathErr := filepath.EvalSymlinks(path)
			if firstErr == nil && pathErr == nil && firstReal != pathReal {
				pl.warnings = append(pl.warnings, fmt.Sprintf("%s: entry runs %s but the edit location is %s; Update from source points the entry at the edit location", claim.item.Name, firstScript[0], path))
			}
		}
		claim.source = path
		latest, err := e.Catalog.LatestVersion(id)
		if err != nil {
			return api.ActionResult{}, err
		}
		previous, err := e.Catalog.VersionFiles(latest)
		if err != nil {
			return api.ActionResult{}, err
		}
		claim.files, _, err = readHookSource(path, previous)
		if err != nil {
			pl.refused = fmt.Sprintf("%s: %v", path, err)
			return e.finish(pl, req)
		}
		claim.version, err = e.Catalog.VersionByDigest(id, catalog.Digest(claim.files))
		if errors.Is(err, catalog.ErrNotFound) {
			claim.save = true
			sourceOps = append(sourceOps, op{Kind: "save_version", Path: path, Detail: "save " + path + " as a new version of " + claim.item.Name})
		} else if err != nil {
			return api.ActionResult{}, err
		}
	}
	sortOps := func(ops []op) {
		slices.SortFunc(ops, func(a, b op) int {
			if a.Path != b.Path {
				return strings.Compare(a.Path, b.Path)
			}
			return strings.Compare(a.Detail, b.Detail)
		})
	}
	sortOps(claimOps)
	sortOps(sourceOps)
	sortOps(removeOps)
	pl.ops = append(pl.ops, claimOps...)
	pl.ops = append(pl.ops, sourceOps...)
	pl.ops = append(pl.ops, removeOps...)
	if err := pr.appendConfigOps(); err != nil {
		return api.ActionResult{}, err
	}
	pl.commit = func() error {
		for _, id := range ids {
			claim := claims[id]
			if claim.save {
				sourceID, err := e.Catalog.AddSource(catalog.Source{Kind: "edit", Label: "edit location", Host: e.Host})
				if err != nil {
					return err
				}
				ref, err := e.Catalog.PutVersion(catalog.NewVersion{Key: claim.item.Key, Kind: claim.item.Kind, Name: claim.item.Name, Tools: claim.item.Tools,
					Files: claim.files, Origin: catalog.Origin{SourceID: sourceID, Path: claim.source, Workspace: "global"}})
				if err != nil {
					return err
				}
				claim.version = ref.VersionID
			}
			claim.placement.VersionID = claim.version
			if claim.rows == nil {
				claim.rows = []catalog.ConfigEntry{}
			}
			if _, err := e.Catalog.SavePlacement(catalog.PlacementChange{Placement: claim.placement, Entries: claim.rows}); err != nil {
				return err
			}
			old, err := e.Catalog.ItemSource(id)
			if err != nil {
				return err
			}
			if old == "" {
				if err := e.Catalog.SetItemSource(id, claim.source); err != nil {
					return err
				}
			}
		}
		return e.Catalog.SetTakeover(catalog.Takeover{WorkspaceID: ws.ID, Kind: "hook", At: time.Now().Unix()})
	}
	return e.finish(pl, req)
}

func commandOf(entry string) string {
	var value struct {
		Command string `json:"command"`
	}
	json.Unmarshal([]byte(entry), &value)
	return value.Command
}
