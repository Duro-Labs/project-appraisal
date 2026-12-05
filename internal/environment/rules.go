package environment

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"appraisal/internal/catalog"
	"appraisal/internal/envfs"
	"appraisal/internal/ingest"
	"github.com/Duro-Labs/project-appraisal/agent-inventory/scan"
)

type ruleEdit struct {
	path          string
	before, after []byte
	mode          uint32
	exists        bool
}

type ruleTarget struct {
	path  string
	tools []string
}

func (e *Env) projectRule(action string, item catalog.ItemInfo, ws catalog.WorkspaceInfo, p catalog.Placement, activate bool) (*plan, error) {
	pl := &plan{action: action, keys: []catalog.PlacementKey{{ItemID: item.ID, WorkspaceID: ws.ID}}}
	refuse := func(format string, args ...any) (*plan, error) {
		pl.refused = fmt.Sprintf(format, args...)
		return pl, nil
	}
	if !ws.Global {
		return e.projectRuleProject(pl, item, ws, p, activate)
	}
	if item.Name == "AGENTS.md" && slices.Contains(p.Tools, "Codex") || item.Name == "CLAUDE.md" && slices.Contains(p.Tools, "Claude") {
		return refuse("this is the file the catalog writes")
	}
	if !slices.Contains(p.Tools, "Codex") || len(p.Tools) != 1 {
		return refuse("Global rule placement for these tools awaits the Claude rules probe")
	}
	if !slices.Contains(item.Tools, "Codex") {
		return refuse("%s is not written for Codex", item.Name)
	}
	if strings.HasSuffix(item.Name, ".rules") {
		return refuse("Codex execution policy rules are not projected")
	}
	target := filepath.Join(e.Homes.Codex, "AGENTS.md")
	rows := []catalog.RuleBlock{}
	if p.ID != 0 {
		var err error
		rows, err = e.Catalog.RuleBlocks(p.ID)
		if err != nil {
			return nil, err
		}
	}
	edit, err := e.openRuleEdit(target)
	if err != nil {
		return refuse("%s: %v", target, err)
	}
	if activate {
		files, err := e.Catalog.VersionFiles(p.VersionID)
		if err != nil {
			return nil, err
		}
		if len(files) != 1 || files[0].Absent || len(files[0].Redacted) != 0 {
			return refuse("%s has no single stored rule file", item.Name)
		}
		key := item.Key
		owner, err := e.Catalog.BlockOwner(target, key)
		if err != nil && !errors.Is(err, catalog.ErrNotFound) {
			return nil, err
		}
		if err == nil && owner != p.ID {
			return refuse("%s block %s is already managed", target, key)
		}
		doc, err := envfs.ParseBlocks(edit.after)
		if err != nil {
			return refuse("%s: %v", target, err)
		}
		block, err := envfs.RenderBlock(key, files[0].Content, doc.EOL)
		if err != nil {
			return refuse("%s: %v", target, err)
		}
		if at, found := doc.Find(key); found {
			if !bytes.Equal(edit.after[at.Start:at.End], block) {
				return refuse("%s block %s %s", target, key, driftRefusal)
			}
			owned := false
			for _, row := range rows {
				owned = owned || row.Active && row.Target == target && row.Key == key
			}
			if !owned {
				return refuse("%s block %s exists without an active placement", target, key)
			}
		} else {
			var addedEOL bool
			beforeKey, err := e.ruleBeforeKey(item, doc)
			if err != nil {
				return nil, err
			}
			edit.after, addedEOL, err = envfs.InsertBlock(edit.after, block, beforeKey)
			if err != nil {
				return refuse("%s: %v", target, err)
			}
			created := ""
			if !edit.exists {
				created = "file"
			} else if addedEOL {
				created = "eol"
			}
			updated := false
			for i := range rows {
				if rows[i].Target == target && rows[i].Key == key {
					rows[i].Tools, rows[i].Block, rows[i].Created, rows[i].Active = []string{"Codex"}, string(block), created, true
					updated = true
				}
			}
			if !updated {
				rows = append(rows, catalog.RuleBlock{Tools: []string{"Codex"}, Target: target, Key: key, Block: string(block), Created: created, Active: true})
			}
		}
	} else {
		for i := range rows {
			row := &rows[i]
			if !row.Active {
				continue
			}
			doc, err := envfs.ParseBlocks(edit.after)
			if err != nil {
				return refuse("%s: %v", target, err)
			}
			at, found := doc.Find(row.Key)
			if !found || !bytes.Equal(edit.after[at.Start:at.End], []byte(row.Block)) {
				return refuse("%s block %s %s", target, row.Key, driftRefusal)
			}
			edit.after, err = envfs.RemoveBlock(edit.after, row.Key, row.Created == "eol")
			if err != nil {
				return refuse("%s: %v", target, err)
			}
			row.Active = false
			if row.Created == "file" && len(edit.after) == 0 {
				edit.after = nil
			}
		}
	}
	if !bytes.Equal(edit.before, edit.after) || edit.exists && edit.after == nil {
		sha := ""
		if edit.exists {
			sum := sha256.Sum256(edit.before)
			sha = hex.EncodeToString(sum[:])
		}
		pl.ops = append(pl.ops, op{Kind: "config", Path: target, Content: edit.after, Mode: edit.mode, SHA: sha, Detail: "Codex rule file"})
	}
	change := catalog.PlacementChange{Placement: p, Blocks: rows}
	pl.placement = &change
	pl.commit = func() error {
		_, err := e.Catalog.SavePlacement(change)
		return err
	}
	return pl, nil
}

func (e *Env) projectRuleProject(pl *plan, item catalog.ItemInfo, ws catalog.WorkspaceInfo, p catalog.Placement, activate bool) (*plan, error) {
	refuse := func(format string, args ...any) (*plan, error) {
		pl.refused = fmt.Sprintf(format, args...)
		return pl, nil
	}
	for _, tool := range p.Tools {
		if !slices.Contains(item.Tools, tool) {
			return refuse("%s is not written for %s", item.Name, tool)
		}
		if tool != "Claude" && tool != "Codex" && tool != "Cursor" {
			return refuse("project rule placement for %s is not supported", tool)
		}
	}
	if strings.HasSuffix(item.Name, ".rules") {
		return refuse("Codex execution policy rules are not projected")
	}
	rows := []catalog.RuleBlock{}
	current := []catalog.Exclude{}
	if p.ID != 0 {
		var err error
		rows, err = e.Catalog.RuleBlocks(p.ID)
		if err != nil {
			return nil, err
		}
		current, err = e.Catalog.Excludes(p.ID)
		if err != nil {
			return nil, err
		}
	}
	targetMap := map[string][]string{}
	if activate {
		for _, path := range ws.Paths {
			if info, err := os.Stat(path); err == nil && info.IsDir() {
				for _, tool := range p.Tools {
					name := "AGENTS.md"
					if tool == "Claude" {
						name = "CLAUDE.md"
					}
					target := filepath.Join(path, name)
					if !slices.Contains(targetMap[target], tool) {
						targetMap[target] = append(targetMap[target], tool)
					}
				}
			} else {
				pl.warnings = append(pl.warnings, fmt.Sprintf("workspace path %s is missing; skipped", path))
			}
		}
	} else {
		for _, row := range rows {
			if row.Active {
				targetMap[row.Target] = row.Tools
			}
		}
	}
	if len(targetMap) == 0 && activate {
		return refuse("%s has no workspace path on disk", ws.Name)
	}
	targets := []ruleTarget{}
	for path, tools := range targetMap {
		targets = append(targets, ruleTarget{path: path, tools: tools})
	}
	slices.SortFunc(targets, func(a, b ruleTarget) int { return strings.Compare(a.path, b.path) })
	var body []byte
	if activate {
		files, err := e.Catalog.VersionFiles(p.VersionID)
		if err != nil {
			return nil, err
		}
		if len(files) != 1 || files[0].Absent || len(files[0].Redacted) != 0 {
			return refuse("%s has no single stored rule file", item.Name)
		}
		body = files[0].Content
	}
	for _, targetInfo := range targets {
		target := targetInfo.path
		checkout, _, ok := scan.Checkout(target)
		if !ok {
			return refuse("%s is not in a git checkout", target)
		}
		rel, err := filepath.Rel(checkout, target)
		if err != nil {
			return nil, err
		}
		tracked, err := e.git(checkout, "ls-files", "--", filepath.ToSlash(rel))
		if err != nil {
			return nil, fmt.Errorf("git ls-files in %s: %w", checkout, err)
		}
		if len(bytes.TrimSpace(tracked)) != 0 {
			return refuse("%s is tracked in git in %s", rel, checkout)
		}
		edit, err := e.openRuleEdit(target)
		if err != nil {
			return refuse("%s: %v", target, err)
		}
		if activate {
			doc, err := envfs.ParseBlocks(edit.after)
			if err != nil {
				return refuse("%s: %v", target, err)
			}
			block, err := envfs.RenderBlock(item.Key, body, doc.EOL)
			if err != nil {
				return refuse("%s: %v", target, err)
			}
			owner, err := e.Catalog.BlockOwner(target, item.Key)
			if err != nil && !errors.Is(err, catalog.ErrNotFound) {
				return nil, err
			}
			if err == nil && owner != p.ID {
				return refuse("%s block %s is already managed", target, item.Key)
			}
			if at, found := doc.Find(item.Key); found {
				if !bytes.Equal(edit.after[at.Start:at.End], block) {
					return refuse("%s block %s %s", target, item.Key, driftRefusal)
				}
				owned := slices.ContainsFunc(rows, func(row catalog.RuleBlock) bool {
					return row.Active && row.Target == target && row.Key == item.Key
				})
				if !owned {
					return refuse("%s block %s exists without an active placement", target, item.Key)
				}
			} else {
				beforeKey, err := e.ruleBeforeKey(item, doc)
				if err != nil {
					return nil, err
				}
				var addedEOL bool
				edit.after, addedEOL, err = envfs.InsertBlock(edit.after, block, beforeKey)
				if err != nil {
					return refuse("%s: %v", target, err)
				}
				created := ""
				if !edit.exists {
					created = "file"
				} else if addedEOL {
					created = "eol"
				}
				found := false
				for i := range rows {
					if rows[i].Target == target && rows[i].Key == item.Key {
						rows[i].Tools, rows[i].Block, rows[i].Created, rows[i].Active = targetInfo.tools, string(block), created, true
						found = true
					}
				}
				if !found {
					rows = append(rows, catalog.RuleBlock{Tools: targetInfo.tools, Target: target, Key: item.Key, Block: string(block), Created: created, Active: true})
				}
			}
		} else {
			for i := range rows {
				row := &rows[i]
				if !row.Active || row.Target != target {
					continue
				}
				doc, err := envfs.ParseBlocks(edit.after)
				if err != nil {
					return refuse("%s: %v", target, err)
				}
				at, found := doc.Find(row.Key)
				if !found || !bytes.Equal(edit.after[at.Start:at.End], []byte(row.Block)) {
					return refuse("%s block %s %s", target, row.Key, driftRefusal)
				}
				edit.after, err = envfs.RemoveBlock(edit.after, row.Key, row.Created == "eol")
				if err != nil {
					return refuse("%s: %v", target, err)
				}
				row.Active = false
				if len(edit.after) == 0 {
					all, err := e.Catalog.RuleBlocksAt(target)
					if err != nil {
						return nil, err
					}
					if slices.ContainsFunc(all, func(other catalog.RuleBlock) bool { return other.Created == "file" }) {
						edit.after = nil
					}
				}
			}
		}
		if !bytes.Equal(edit.before, edit.after) || edit.exists && edit.after == nil {
			sha := ""
			if edit.exists {
				sum := sha256.Sum256(edit.before)
				sha = hex.EncodeToString(sum[:])
			}
			pl.ops = append(pl.ops, op{Kind: "config", Path: target, Content: edit.after, Mode: edit.mode, SHA: sha, Detail: "project rule file"})
		}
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
		all, err := e.Catalog.ExcludePatterns(gitCommon)
		if err != nil {
			return nil, err
		}
		if row.Created == "file" || slices.Contains(all, pattern) {
			roots = append(roots, &root{gitCommon: gitCommon, pattern: pattern})
		}
	}
	pr := &projector{e: e, pl: pl, placement: p}
	excludes, err := pr.excludes(roots, current)
	if err != nil {
		return nil, err
	}
	change := catalog.PlacementChange{Placement: p, Blocks: rows, Excludes: excludes}
	pl.placement = &change
	pl.commit = func() error {
		_, err := e.Catalog.SavePlacement(change)
		return err
	}
	return pl, nil
}

func (e *Env) ruleBeforeKey(item catalog.ItemInfo, doc envfs.MarkdownDoc) (string, error) {
	loc, err := e.Catalog.ItemSource(item.ID)
	if err != nil {
		return "", err
	}
	path, slug := splitSectionLoc(loc)
	if slug == "" {
		return "", nil
	}
	body, _, err := readRuleFile(path)
	if err != nil {
		return "", err
	}
	_, slugs, _ := ingest.Sections(body)
	index := slices.Index(slugs, slug)
	if index < 0 {
		return "", fmt.Errorf("section %q is gone from %s", slug, path)
	}
	for _, block := range doc.Blocks {
		other, err := e.Catalog.ItemByKey(block.Key)
		if errors.Is(err, catalog.ErrNotFound) {
			continue
		}
		if err != nil {
			return "", err
		}
		otherLoc, err := e.Catalog.ItemSource(other.ID)
		if err != nil {
			return "", err
		}
		otherPath, otherSlug := splitSectionLoc(otherLoc)
		if otherPath == path && slices.Index(slugs, otherSlug) > index {
			return block.Key, nil
		}
	}
	return "", nil
}

func (e *Env) openRuleEdit(path string) (ruleEdit, error) {
	edit := ruleEdit{path: path, mode: 0o644}
	if link, target, ok := e.linkedOnTheWay(filepath.Dir(path)); ok {
		return edit, fmt.Errorf("%s linked to %s", link, target)
	}
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return edit, nil
	}
	if err != nil {
		return edit, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return edit, fmt.Errorf("linked target")
	}
	if !info.Mode().IsRegular() {
		return edit, fmt.Errorf("not a regular file")
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return edit, err
	}
	if _, err := envfs.ParseBlocks(body); err != nil {
		return edit, err
	}
	edit.exists, edit.mode, edit.before, edit.after = true, uint32(info.Mode().Perm()), body, bytes.Clone(body)
	return edit, nil
}
