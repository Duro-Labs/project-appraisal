package environment

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"appraisal/internal/api"
	"appraisal/internal/catalog"
	"appraisal/internal/envfs"
	"github.com/Duro-Labs/project-appraisal/agent-inventory/scan"
)

func (e *Env) revertRuleDrift(req api.ActionRequest, item catalog.ItemInfo, p catalog.Placement, rows []catalog.RuleBlock) (api.ActionResult, error) {
	pl := &plan{action: req.Action, keys: []catalog.PlacementKey{{ItemID: item.ID, WorkspaceID: p.WorkspaceID}}}
	edits := map[string]*ruleEdit{}
	for _, row := range rows {
		if !row.Active {
			continue
		}
		edit := edits[row.Target]
		if edit == nil {
			opened, err := e.openRuleEdit(row.Target)
			if err != nil {
				return e.refuse(req, fmt.Sprintf("%s is unreadable: %v", row.Target, err))
			}
			edit = &opened
			edits[row.Target] = edit
		}
		doc, err := envfs.ParseBlocks(edit.after)
		if err != nil {
			return e.refuse(req, fmt.Sprintf("%s is unreadable: %v", row.Target, err))
		}
		at, found := doc.Find(row.Key)
		if found && bytes.Equal(edit.after[at.Start:at.End], []byte(row.Block)) {
			continue
		}
		if found {
			edit.after, err = envfs.ReplaceBlock(edit.after, row.Key, []byte(row.Block))
		} else {
			beforeKey, berr := e.ruleBeforeKey(item, doc)
			if berr != nil {
				return api.ActionResult{}, berr
			}
			edit.after, _, err = envfs.InsertBlock(edit.after, []byte(row.Block), beforeKey)
		}
		if err != nil {
			return e.refuse(req, fmt.Sprintf("%s: %v", row.Target, err))
		}
	}
	for _, path := range slices.Sorted(maps.Keys(edits)) {
		edit := edits[path]
		if bytes.Equal(edit.before, edit.after) {
			continue
		}
		sha := ""
		if edit.exists {
			sum := sha256.Sum256(edit.before)
			sha = hex.EncodeToString(sum[:])
		}
		pl.ops = append(pl.ops, op{Kind: "config", Path: path, Content: edit.after, Mode: edit.mode, SHA: sha, Detail: "restore managed rule block"})
	}
	if len(pl.ops) == 0 {
		return e.refuse(req, "no drift to revert")
	}
	return e.finish(pl, req)
}

func (e *Env) adoptRuleDrift(req api.ActionRequest, item catalog.ItemInfo, ws catalog.WorkspaceInfo, p catalog.Placement, rows []catalog.RuleBlock) (api.ActionResult, error) {
	pl := &plan{action: req.Action, keys: []catalog.PlacementKey{{ItemID: item.ID, WorkspaceID: ws.ID}}}
	var adopted []byte
	unchanged := 0
	for i := range rows {
		row := &rows[i]
		if !row.Active {
			continue
		}
		edit, err := e.openRuleEdit(row.Target)
		if err != nil {
			return e.refuse(req, fmt.Sprintf("%s is unreadable: %v", row.Target, err))
		}
		if !edit.exists {
			row.Active = false
			pl.ops = append(pl.ops, op{Kind: "adopt_block", Path: row.Target, Detail: row.Key + " is gone"})
			continue
		}
		doc, err := envfs.ParseBlocks(edit.after)
		if err != nil {
			return e.refuse(req, fmt.Sprintf("%s is unreadable: %v", row.Target, err))
		}
		at, found := doc.Find(row.Key)
		if !found {
			row.Active = false
			pl.ops = append(pl.ops, op{Kind: "adopt_block", Path: row.Target, Detail: row.Key + " is gone"})
			continue
		}
		block := edit.after[at.Start:at.End]
		if bytes.Equal(block, []byte(row.Block)) {
			unchanged++
			continue
		}
		body := envfs.BlockBody(block)
		if adopted != nil && !bytes.Equal(adopted, body) {
			return e.refuse(req, "the rule copies differ; revert one first")
		}
		adopted = body
		row.Block = string(block)
		pl.ops = append(pl.ops, op{Kind: "adopt_block", Path: row.Target, Detail: "save edited block of " + item.Name})
	}
	if adopted != nil && unchanged > 0 {
		return e.refuse(req, "the rule copies differ; revert one first")
	}
	if len(pl.ops) == 0 {
		return e.refuse(req, "no drift to adopt")
	}
	active := slices.ContainsFunc(rows, func(row catalog.RuleBlock) bool { return row.Active })
	if !active {
		p.State = "inactive"
	}
	excludes, err := e.ruleExcludes(pl, p, rows)
	if err != nil {
		return api.ActionResult{}, err
	}
	change := catalog.PlacementChange{Placement: p, Blocks: rows, Excludes: excludes}
	pl.placement = &change
	pl.commit = func() error {
		_, err := e.Catalog.SavePlacement(change)
		return err
	}
	if adopted != nil {
		previous, err := e.Catalog.VersionFiles(p.VersionID)
		if err != nil {
			return api.ActionResult{}, err
		}
		if len(previous) != 1 {
			return e.refuse(req, "rule version has more than one file")
		}
		file := previous[0]
		file.Content, file.SHA, file.Absent, file.Size = adopted, "", false, 0
		pl.ops = append([]op{{Kind: "save_version", Path: item.Name, Detail: "save edited rule block"}}, pl.ops...)
		if loc, err := e.Catalog.ItemSource(item.ID); err != nil {
			return api.ActionResult{}, err
		} else if loc != "" {
			pl.warnings = append(pl.warnings, "the edit location still has the old text; copy the change to "+loc)
		}
		pl.commit = func() error {
			src, err := e.Catalog.AddSource(catalog.Source{Kind: "adopt", Label: "adopted drift", Host: e.Host})
			if err != nil {
				return err
			}
			ref, err := e.Catalog.PutVersion(catalog.NewVersion{Key: item.Key, Kind: item.Kind, Name: item.Name, Tools: item.Tools,
				Files: []catalog.File{file}, Origin: catalog.Origin{SourceID: src, Path: item.Name, Workspace: ws.Key}})
			if err != nil {
				return err
			}
			change.Placement.VersionID = ref.VersionID
			_, err = e.Catalog.SavePlacement(change)
			return err
		}
	}
	return e.finish(pl, req)
}

func (e *Env) ruleDrift(rows []catalog.RuleBlock) []api.DriftFile {
	out := []api.DriftFile{}
	for _, row := range rows {
		if !row.Active {
			continue
		}
		edit, err := e.openRuleEdit(row.Target)
		if err != nil {
			out = append(out, api.DriftFile{Path: row.Target, Status: "unreadable", Detail: err.Error()})
			continue
		}
		if !edit.exists {
			out = append(out, api.DriftFile{Path: row.Target, Status: "missing", Detail: row.Key})
			continue
		}
		doc, err := envfs.ParseBlocks(edit.after)
		if err != nil {
			out = append(out, api.DriftFile{Path: row.Target, Status: "unreadable", Detail: err.Error()})
			continue
		}
		block, found := doc.Find(row.Key)
		status := ""
		switch {
		case !found:
			status = "missing"
		case !bytes.Equal(edit.after[block.Start:block.End], []byte(row.Block)):
			status = "changed"
		}
		if status != "" {
			out = append(out, api.DriftFile{Path: row.Target, Status: status, Detail: fmt.Sprintf("%s in %s", row.Key, row.Target)})
		}
	}
	slices.SortFunc(out, func(a, b api.DriftFile) int {
		if c := strings.Compare(a.Path, b.Path); c != 0 {
			return c
		}
		return strings.Compare(a.Detail, b.Detail)
	})
	return out
}

func (e *Env) ruleExcludes(pl *plan, p catalog.Placement, rows []catalog.RuleBlock) ([]catalog.Exclude, error) {
	current, err := e.Catalog.Excludes(p.ID)
	if err != nil {
		return nil, err
	}
	roots := []*root{}
	for _, row := range rows {
		if !row.Active {
			continue
		}
		checkout, gitCommon, ok := scan.Checkout(row.Target)
		if !ok {
			continue
		}
		rel, err := filepath.Rel(checkout, row.Target)
		if err != nil {
			return nil, err
		}
		pattern := "/" + filepath.ToSlash(rel)
		if slices.ContainsFunc(current, func(x catalog.Exclude) bool { return x.GitCommon == gitCommon && x.Pattern == pattern }) {
			roots = append(roots, &root{gitCommon: gitCommon, pattern: pattern})
		}
	}
	pr := &projector{e: e, pl: pl, placement: p}
	return pr.excludes(roots, current)
}

func (e *Env) ruleTargets(placementID int64) ([]string, error) {
	rows, err := e.Catalog.RuleBlocks(placementID)
	if err != nil {
		return nil, err
	}
	paths := []string{}
	for _, row := range rows {
		if row.Active && !slices.Contains(paths, row.Target) {
			paths = append(paths, row.Target)
		}
	}
	slices.Sort(paths)
	return paths, nil
}
