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

func (e *Env) projectRule(action string, item catalog.ItemInfo, ws catalog.WorkspaceInfo, p catalog.Placement, activate bool, opts options) (*plan, error) {
	pl := &plan{action: action, keys: []catalog.PlacementKey{{ItemID: item.ID, WorkspaceID: ws.ID}}}
	refuse := func(format string, args ...any) (*plan, error) {
		pl.refused = fmt.Sprintf(format, args...)
		return pl, nil
	}
	if !ws.Global {
		return e.projectRuleProject(pl, item, ws, p, activate, opts)
	}
	if item.Name == "AGENTS.md" && slices.Contains(p.Tools, "Codex") || item.Name == "CLAUDE.md" && slices.Contains(p.Tools, "Claude") {
		return refuse("this is the file the catalog writes")
	}
	if strings.HasSuffix(item.Name, ".rules") {
		return refuse("Codex execution policy rules are not projected")
	}
	var targets []ruleTarget
	for _, tool := range p.Tools {
		if !slices.Contains(item.Tools, tool) {
			return refuse("%s is not written for %s", item.Name, tool)
		}
		switch tool {
		case "Codex":
			targets = append(targets, ruleTarget{path: filepath.Join(e.Homes.Codex, "AGENTS.md"), tools: []string{"Codex"}})
		case "Claude":
			targets = append(targets, ruleTarget{path: globalClaudeRuleFile(e.Homes.Claude, item), tools: []string{"Claude"}})
		default:
			return refuse("Global rule placement for %s is not supported", tool)
		}
	}
	rows := []catalog.RuleBlock{}
	if p.ID != 0 {
		var err error
		rows, err = e.Catalog.RuleBlocks(p.ID)
		if err != nil {
			return nil, err
		}
	}
	if !activate {
		for _, row := range rows {
			if row.Active && !slices.ContainsFunc(targets, func(t ruleTarget) bool { return t.path == row.Target }) {
				targets = append(targets, ruleTarget{path: row.Target, tools: row.Tools})
			}
		}
	}
	var content []byte
	if activate {
		files, err := e.ruleVersionFiles(p, opts)
		if err != nil {
			return nil, err
		}
		if len(files) != 1 || files[0].Absent || len(files[0].Redacted) != 0 {
			return refuse("%s has no single stored rule file", item.Name)
		}
		content = files[0].Content
	}
	for _, t := range targets {
		var why string
		var err error
		rows, why, err = e.globalRuleTarget(pl, item, p, rows, t, content, activate)
		if err != nil {
			return nil, err
		}
		if why != "" {
			return refuse("%s", why)
		}
	}
	change := catalog.PlacementChange{Placement: p, Blocks: rows}
	pl.placement = &change
	pl.commit = func() error {
		_, err := e.Catalog.SavePlacement(change)
		return err
	}
	return pl, nil
}

// globalClaudeRuleFile gives each Global Claude rule its own file, so claudeMdExcludes can drop exactly one.
func globalClaudeRuleFile(claudeHome string, item catalog.ItemInfo) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSuffix(strings.Replace(item.Name, ".md#", "-", 1), ".md")) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	return filepath.Join(claudeHome, "rules", strings.Trim(b.String(), "-")+".md")
}

func (e *Env) globalRuleTarget(pl *plan, item catalog.ItemInfo, p catalog.Placement, rows []catalog.RuleBlock, t ruleTarget, content []byte, activate bool) ([]catalog.RuleBlock, string, error) {
	target, key := t.path, item.Key
	edit, err := e.openRuleEdit(target)
	if err != nil {
		return rows, fmt.Sprintf("%s: %v", target, err), nil
	}
	if activate {
		owner, err := e.Catalog.BlockOwner(target, key)
		if err != nil && !errors.Is(err, catalog.ErrNotFound) {
			return rows, "", err
		}
		if err == nil && owner != p.ID {
			return rows, fmt.Sprintf("%s block %s is already managed", target, key), nil
		}
		doc, err := envfs.ParseBlocks(edit.after)
		if err != nil {
			return rows, fmt.Sprintf("%s: %v", target, err), nil
		}
		block, err := envfs.RenderBlock(key, content, doc.EOL)
		if err != nil {
			return rows, fmt.Sprintf("%s: %v", target, err), nil
		}
		if at, found := doc.Find(key); found {
			why := ""
			if edit.after, why, err = rerenderOwned(edit.after, rows, target, key, at, block); err != nil || why != "" {
				return rows, why, err
			}
		} else {
			beforeKey, err := e.ruleBeforeKey(item, doc)
			if err != nil {
				return rows, "", err
			}
			var addedEOL bool
			edit.after, addedEOL, err = envfs.InsertBlock(edit.after, block, beforeKey)
			if err != nil {
				return rows, fmt.Sprintf("%s: %v", target, err), nil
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
					rows[i].Tools, rows[i].Block, rows[i].Created, rows[i].Active = t.tools, string(block), created, true
					updated = true
				}
			}
			if !updated {
				rows = append(rows, catalog.RuleBlock{Tools: t.tools, Target: target, Key: key, Block: string(block), Created: created, Active: true})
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
				return rows, fmt.Sprintf("%s: %v", target, err), nil
			}
			at, found := doc.Find(row.Key)
			if !found || !bytes.Equal(edit.after[at.Start:at.End], []byte(row.Block)) {
				return rows, fmt.Sprintf("%s block %s %s", target, row.Key, driftRefusal), nil
			}
			edit.after, err = envfs.RemoveBlock(edit.after, row.Key, row.Created == "eol")
			if err != nil {
				return rows, fmt.Sprintf("%s: %v", target, err), nil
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
		if !edit.exists && filepath.Base(filepath.Dir(target)) == "rules" {
			if _, err := os.Lstat(filepath.Dir(target)); errors.Is(err, fs.ErrNotExist) {
				pl.ops = append(pl.ops, op{Kind: "mkdir", Path: filepath.Dir(target)})
			}
		}
		pl.ops = append(pl.ops, op{Kind: "config", Path: target, Content: edit.after, Mode: edit.mode, SHA: sha, Detail: strings.Join(t.tools, " + ") + " rule file"})
	}
	return rows, "", nil
}

func (e *Env) projectRuleProject(pl *plan, item catalog.ItemInfo, ws catalog.WorkspaceInfo, p catalog.Placement, activate bool, opts options) (*plan, error) {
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
		files, err := e.ruleVersionFiles(p, opts)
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
				why := ""
				if edit.after, why, err = rerenderOwned(edit.after, rows, target, item.Key, at, block); err != nil {
					return nil, err
				} else if why != "" {
					return refuse("%s", why)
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

func (e *Env) ruleVersionFiles(p catalog.Placement, opts options) ([]catalog.File, error) {
	if opts.files != nil {
		return opts.files, nil
	}
	return e.Catalog.VersionFiles(p.VersionID)
}

// rerenderOwned replaces a block the placement owns when it still holds the recorded bytes; anything else is drift.
func rerenderOwned(body []byte, rows []catalog.RuleBlock, target, key string, at envfs.Block, block []byte) ([]byte, string, error) {
	i := slices.IndexFunc(rows, func(row catalog.RuleBlock) bool { return row.Active && row.Target == target && row.Key == key })
	if i < 0 {
		return body, fmt.Sprintf("%s block %s exists without an active placement", target, key), nil
	}
	current := body[at.Start:at.End]
	if bytes.Equal(current, block) {
		return body, "", nil
	}
	if !bytes.Equal(current, []byte(rows[i].Block)) {
		return body, fmt.Sprintf("%s block %s %s", target, key, driftRefusal), nil
	}
	out, err := envfs.ReplaceBlock(body, key, block)
	if err != nil {
		return body, fmt.Sprintf("%s: %v", target, err), nil
	}
	rows[i].Block = string(block)
	return out, "", nil
}
