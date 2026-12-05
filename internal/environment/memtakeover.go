package environment

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"appraisal/internal/api"
	"appraisal/internal/catalog"
	"appraisal/internal/envfs"
	"appraisal/internal/ingest"
)

type memoryClaim struct {
	item      catalog.ItemInfo
	placement catalog.Placement
	rows      []catalog.Projection
	lines     []catalog.MemoryLine
	file      catalog.File
	path      string
	save      bool
}

func (e *Env) takeOverMemories(req api.ActionRequest) (api.ActionResult, error) {
	if req.WorkspaceID == 0 {
		return api.ActionResult{}, badRequest("take_over needs WorkspaceID")
	}
	ws, err := e.Catalog.WorkspaceInfo(req.WorkspaceID)
	if err != nil {
		return api.ActionResult{}, err
	}
	pl := &plan{action: api.ActionTakeOver, workspaces: []int64{ws.ID}}
	folders, warnings, refused, err := e.memoryFolders(ws)
	if err != nil {
		return api.ActionResult{}, err
	}
	pl.warnings = append(pl.warnings, warnings...)
	if refused != "" {
		pl.refused = refused
		return e.finish(pl, req)
	}
	claims := map[int64]*memoryClaim{}
	var fileOps, saveOps, lineOps []op
	var unknown []string
	for _, folder := range folders {
		entries, err := os.ReadDir(folder.dir)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return api.ActionResult{}, err
		}
		index, _, err := readMemoryIndex(folder.index)
		if err != nil {
			pl.refused = fmt.Sprintf("%s: %v; fix it by hand", folder.index, err)
			return e.finish(pl, req)
		}
		lines, _ := envfs.ParseIndex(index)
		for _, entry := range entries {
			name := entry.Name()
			if !entry.Type().IsRegular() || name == memoryIndex || strings.HasPrefix(name, ".") || filepath.Ext(name) != ".md" {
				continue
			}
			path := filepath.Join(folder.dir, name)
			if _, err := e.Catalog.ProjectionAt(path); err == nil {
				continue
			} else if !errors.Is(err, catalog.ErrNotFound) {
				return api.ActionResult{}, err
			}
			itemID, err := e.Catalog.MemoryFindingAt(path)
			if errors.Is(err, catalog.ErrNotFound) {
				unknown = append(unknown, name)
				continue
			}
			if err != nil {
				return api.ActionResult{}, err
			}
			file, err := ingest.DiskFile(name, path)
			if err != nil {
				return api.ActionResult{}, err
			}
			if file.Absent {
				pl.warnings = append(pl.warnings, path+" is too large to keep in the catalog; left as it is")
				continue
			}
			claim := claims[itemID]
			if claim == nil {
				item, err := e.Catalog.ItemInfo(itemID)
				if err != nil {
					return api.ActionResult{}, err
				}
				p, err := e.Catalog.Placement(itemID, ws.ID)
				if errors.Is(err, catalog.ErrNotFound) {
					p = catalog.Placement{ItemID: itemID, WorkspaceID: ws.ID}
				} else if err != nil {
					return api.ActionResult{}, err
				}
				claim = &memoryClaim{item: item, placement: p, file: file, path: path}
				if p.ID != 0 {
					if claim.rows, err = e.Catalog.Projections(p.ID); err != nil {
						return api.ActionResult{}, err
					}
					if claim.lines, err = e.Catalog.MemoryLines(p.ID); err != nil {
						return api.ActionResult{}, err
					}
				}
				v, err := e.Catalog.VersionByDigest(itemID, catalog.Digest([]catalog.File{file}))
				if errors.Is(err, catalog.ErrNotFound) {
					claim.save = true
					saveOps = append(saveOps, op{Kind: "save_version", Path: path, Detail: "save " + name + " as a new version: it changed since the scan"})
				} else if err != nil {
					return api.ActionResult{}, err
				}
				claim.placement.VersionID = v
				claims[itemID] = claim
			} else if string(claim.file.Content) != string(file.Content) {
				pl.refused = fmt.Sprintf("%s and %s hold different copies of %s; take over one clone at a time", claim.path, path, name)
				return e.finish(pl, req)
			}
			sha := shaHex(file.Content)
			claim.rows = append(claim.rows, catalog.Projection{Path: path, Root: folder.dir, Location: memoryLocation, Type: "file", SHA: sha, Mode: file.Mode})
			claim.placement.State, claim.placement.Tools = "active", []string{"Claude"}
			fileOps = append(fileOps, op{Kind: "claim_memory", Path: path, SHA: sha, Detail: name + " (claimed in place)"})
			linking := envfs.IndexLinksTo(lines, name)
			if len(linking) != 1 {
				pl.warnings = append(pl.warnings, fmt.Sprintf("%s: %d index lines link %s; no line claimed", folder.index, len(linking), name))
				continue
			}
			if _, err := e.Catalog.MemoryLineOwner(folder.index, name); err == nil {
				continue
			}
			row := catalog.MemoryLine{Index: folder.index, File: name, Line: linking[0].Text, After: lineBefore(index, linking[0].N), Active: true}
			claim.lines = slices.DeleteFunc(claim.lines, func(l catalog.MemoryLine) bool { return l.Index == folder.index })
			claim.lines = append(claim.lines, row)
			lineOps = append(lineOps, op{Kind: "claim_line", Path: folder.index, SHA: shaHex(index), Detail: "index line for " + name + " (claimed in place)"})
		}
	}
	if len(unknown) > 0 {
		slices.Sort(unknown)
		pl.warnings = append(pl.warnings, fmt.Sprintf("%d memory files are not in the catalog yet: run appraisal catalog scan; they stay as they are: %s", len(unknown), strings.Join(unknown, ", ")))
	}
	if len(claims) == 0 {
		pl.refused = "no unmanaged memories to take over"
		return e.finish(pl, req)
	}
	ids := make([]int64, 0, len(claims))
	for id := range claims {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		pl.keys = append(pl.keys, catalog.PlacementKey{ItemID: id, WorkspaceID: ws.ID})
	}
	for _, ops := range [][]op{fileOps, saveOps, lineOps} {
		slices.SortFunc(ops, func(a, b op) int {
			if c := strings.Compare(a.Path, b.Path); c != 0 {
				return c
			}
			return strings.Compare(a.Detail, b.Detail)
		})
		pl.ops = append(pl.ops, ops...)
	}
	pl.commit = func() error {
		for _, id := range ids {
			claim := claims[id]
			if claim.save {
				src, err := e.Catalog.AddSource(catalog.Source{Kind: "edit", Label: "taken over", Host: e.Host})
				if err != nil {
					return err
				}
				ref, err := e.Catalog.PutVersion(catalog.NewVersion{Key: claim.item.Key, Kind: claim.item.Kind, Name: claim.item.Name, Tools: claim.item.Tools,
					Files: []catalog.File{claim.file}, Origin: catalog.Origin{SourceID: src, Path: claim.path, Workspace: ws.Key}})
				if err != nil {
					return err
				}
				claim.placement.VersionID = ref.VersionID
			}
			lines := claim.lines
			if lines == nil {
				lines = []catalog.MemoryLine{}
			}
			if _, err := e.Catalog.SavePlacement(catalog.PlacementChange{Placement: claim.placement, Projections: claim.rows, MemoryLines: lines}); err != nil {
				return err
			}
		}
		return e.Catalog.SetTakeover(catalog.Takeover{WorkspaceID: ws.ID, Kind: "memory", At: time.Now().Unix()})
	}
	return e.finish(pl, req)
}
