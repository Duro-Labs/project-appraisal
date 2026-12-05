package environment

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"appraisal/internal/catalog"
	"appraisal/internal/envfs"
	"github.com/Duro-Labs/project-appraisal/agent-inventory/scan"
)

type hookTarget struct {
	tool, path string
	schema     envfs.HookSchema
}

type configEdit struct {
	path, tool string
	schema     envfs.HookSchema
	exists     bool
	mode       uint32
	before     []byte
	cur        []byte
}

type hookPlanner struct {
	e        *Env
	pl       *plan
	item     catalog.ItemInfo
	ws       catalog.WorkspaceInfo
	p        catalog.Placement
	rows     []catalog.ConfigEntry
	edits    map[string]*configEdit
	order    []string
	refusals []string
}

func (e *Env) placementPlan(action string, item catalog.ItemInfo, ws catalog.WorkspaceInfo, p catalog.Placement, activate bool, opts options) (*plan, error) {
	if activate && !ws.Global {
		if why, err := e.excludedHere(item, ws); err != nil || why != "" {
			return &plan{action: action, refused: why}, err
		}
	}
	if item.Kind == "hook" {
		return e.projectHook(action, item, ws, p, activate)
	}
	if item.Kind == "plugin" {
		return e.projectPlugin(action, item, ws, p, activate)
	}
	if item.Kind == "memory" {
		return e.projectMemory(action, item, ws, p, activate)
	}
	if item.Kind == "rule" {
		if strings.HasSuffix(item.Name, ".mdc") && !ws.Global {
			return e.project(action, item, ws, p, activate, opts)
		}
		return e.projectRule(action, item, ws, p, activate, opts)
	}
	return e.project(action, item, ws, p, activate, opts)
}

func (e *Env) hookTarget(tool string, ws catalog.WorkspaceInfo) (hookTarget, string) {
	if !ws.Global {
		return hookTarget{}, "project hook placements come in a later phase"
	}
	switch tool {
	case "Claude":
		return hookTarget{tool: tool, path: filepath.Join(e.Homes.Claude, "settings.json"), schema: envfs.HooksNested}, ""
	case "Codex":
		return hookTarget{tool: tool, path: filepath.Join(e.Homes.Codex, "hooks.json"), schema: envfs.HooksNested}, ""
	case "Cursor":
		return hookTarget{}, "Cursor hook entries are not supported yet"
	}
	return hookTarget{}, "unsupported hook tool " + tool
}

func scriptTokens(command string) []string {
	home, _ := os.UserHomeDir()
	var out []string
	for _, field := range strings.Fields(command) {
		field = strings.Trim(field, `'"`)
		for _, prefix := range []string{"~/", "$HOME/", "${HOME}/"} {
			if rest, ok := strings.CutPrefix(field, prefix); ok && home != "" {
				field = filepath.Join(home, rest)
				break
			}
		}
		if !filepath.IsAbs(field) || !scan.HookFile(filepath.Base(field)) {
			continue
		}
		if info, err := os.Stat(field); err == nil && info.Mode().IsRegular() {
			out = append(out, field)
		}
	}
	return out
}

func runsScript(entry []byte, resolved string) bool {
	var spec struct {
		Command string `json:"command"`
	}
	if err := json.Unmarshal(entry, &spec); err != nil {
		return false
	}
	for _, path := range scriptTokens(spec.Command) {
		if canonical, err := filepath.EvalSymlinks(path); err == nil && canonical == resolved {
			return true
		}
	}
	return false
}

func codexTrustWarning(path string, n int) string {
	if n == 1 {
		return fmt.Sprintf("%s: 1 Codex hook entry is new or moved; Codex runs them only after they are trusted again", path)
	}
	return fmt.Sprintf("%s: %d Codex hook entries are new or moved; Codex runs them only after they are trusted again", path, n)
}

func (pr *hookPlanner) refuse(format string, args ...any) {
	pr.refusals = append(pr.refusals, fmt.Sprintf(format, args...))
}

func (pr *hookPlanner) open(target hookTarget) *configEdit {
	if edit := pr.edits[target.path]; edit != nil {
		return edit
	}
	parent := filepath.Dir(target.path)
	if info, err := os.Lstat(parent); err == nil && info.Mode()&os.ModeSymlink != 0 {
		link, _ := os.Readlink(parent)
		pr.refuse("%s linked to %s: take over or unlink first", parent, link)
		return nil
	}
	if link, dest, ok := pr.e.linkedOnTheWay(parent); ok {
		pr.refuse("%s linked to %s: take over or unlink first", link, dest)
		return nil
	}
	edit := &configEdit{path: target.path, tool: target.tool, schema: target.schema, mode: 0o644}
	info, err := os.Lstat(target.path)
	if errors.Is(err, fs.ErrNotExist) {
		pr.edits[target.path] = edit
		pr.order = append(pr.order, target.path)
		return edit
	}
	if err != nil {
		pr.refuse("%s: %v", target.path, err)
		return nil
	}
	if info.Mode()&os.ModeSymlink != 0 {
		link, _ := os.Readlink(target.path)
		pr.refuse("%s linked to %s: take over or unlink first", target.path, link)
		return nil
	}
	if !info.Mode().IsRegular() {
		pr.refuse("%s is not a file", target.path)
		return nil
	}
	body, err := os.ReadFile(target.path)
	if err != nil {
		pr.refuse("%s: %v", target.path, err)
		return nil
	}
	if _, err := envfs.ListHookEntries(body, target.schema); err != nil {
		pr.refuse("%s: %v", target.path, err)
		return nil
	}
	edit.exists, edit.mode, edit.before, edit.cur = true, uint32(info.Mode().Perm()), body, bytes.Clone(body)
	pr.edits[target.path] = edit
	pr.order = append(pr.order, target.path)
	return edit
}

func (pr *hookPlanner) exactIn(edit *configEdit, row catalog.ConfigEntry) (int, error) {
	if edit.cur == nil {
		return 0, nil
	}
	entries, err := envfs.ListHookEntries(edit.cur, edit.schema)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, at := range entries {
		if at.Event == row.Event && at.Matcher == row.Matcher && bytes.Equal(at.Bytes, []byte(row.Entry)) {
			count++
		}
	}
	return count, nil
}

func (pr *hookPlanner) removeActive() error {
	for i := len(pr.rows) - 1; i >= 0; i-- {
		row := &pr.rows[i]
		if !row.Active || pr.p.State == "active" && slices.Contains(pr.p.Tools, row.Tool) {
			continue
		}
		target, why := pr.e.hookTarget(row.Tool, pr.ws)
		if why != "" {
			pr.refuse("%s", why)
			return nil
		}
		if row.Config != target.path {
			pr.refuse("%s is not the %s hook config", row.Config, row.Tool)
			return nil
		}
		edit := pr.open(target)
		if edit == nil {
			return nil
		}
		if edit.cur == nil {
			pr.refuse("%s %s %s", row.Config, envfs.HookWhere(row.Event, row.Matcher), driftRefusal)
			return nil
		}
		out, err := envfs.RemoveHookEntry(edit.cur, edit.schema, row.Event, row.Matcher, []byte(row.Entry), row.Created)
		if errors.Is(err, envfs.ErrHookEntryMissing) {
			pr.refuse("%s %s %s", row.Config, envfs.HookWhere(row.Event, row.Matcher), driftRefusal)
			return nil
		}
		if err != nil {
			pr.refuse("%s: %v", row.Config, err)
			return nil
		}
		edit.cur = out
		row.Active = false
		pr.pl.ops = append(pr.pl.ops, op{Kind: "remove_entry", Path: row.Config, Detail: envfs.HookWhere(row.Event, row.Matcher) + " · " + pr.item.Name + " (removed)"})
	}
	return nil
}

func (pr *hookPlanner) activate() error {
	for _, tool := range pr.p.Tools {
		if !slices.Contains(pr.item.Tools, tool) {
			pr.refuse("%s is not written for %s", pr.item.Name, tool)
			return nil
		}
	}
	if !pr.ws.Global {
		pr.refuse("project hook placements come in a later phase")
		return nil
	}
	for _, tool := range pr.p.Tools {
		if _, why := pr.e.hookTarget(tool, pr.ws); why != "" {
			pr.refuse("%s", why)
			return nil
		}
	}
	src, err := pr.e.sourceStatus(pr.item)
	if err != nil {
		return err
	}
	switch src.State {
	case "":
		pr.refuse("%s has no edit location: set its script first", pr.item.Name)
		return nil
	case "missing":
		pr.refuse("edit location %s is missing", src.Path)
		return nil
	case "unreadable":
		pr.refuse("edit location unreadable: %s", src.Err)
		return nil
	}
	want, err := filepath.EvalSymlinks(src.Path)
	if err != nil {
		return err
	}
	if err := pr.removeActive(); err != nil || len(pr.refusals) > 0 {
		return err
	}
	for _, tool := range pr.p.Tools {
		target, _ := pr.e.hookTarget(tool, pr.ws)
		active := false
		var desired []int
		for i := range pr.rows {
			if pr.rows[i].Tool != tool {
				continue
			}
			if pr.rows[i].Active {
				active = true
			} else if pr.rows[i].Config == target.path {
				desired = append(desired, i)
			}
		}
		if active {
			continue
		}
		if len(desired) == 0 {
			bindings, err := pr.e.Catalog.HookBindingsFor(pr.item.ID, tool, "global")
			if err != nil {
				return err
			}
			for _, b := range bindings {
				if b.Config != target.path {
					continue
				}
				pr.rows = append(pr.rows, catalog.ConfigEntry{Tool: tool, Config: b.Config, Event: b.Event, Matcher: b.Matcher, Entry: b.Entry})
				desired = append(desired, len(pr.rows)-1)
			}
		}
		if len(desired) == 0 {
			pr.refuse("%s has no %s hook entry to copy; add one to %s and rescan", pr.item.Name, tool, target.path)
			return nil
		}
		edit := pr.open(target)
		if edit == nil {
			return nil
		}
		for _, index := range desired {
			row := &pr.rows[index]
			if !runsScript([]byte(row.Entry), want) {
				var command struct {
					Command string `json:"command"`
				}
				json.Unmarshal([]byte(row.Entry), &command)
				pr.refuse("%s %s runs %s, not the edit location %s", row.Config, envfs.HookWhere(row.Event, row.Matcher), command.Command, src.Path)
				return nil
			}
			owner, err := pr.e.Catalog.EntryOwner(row.Config, row.Event, row.Matcher, row.Entry)
			if err != nil && !errors.Is(err, catalog.ErrNotFound) {
				return err
			}
			if err == nil && owner != pr.p.ID {
				placement, err := pr.e.Catalog.PlacementByID(owner)
				if err != nil {
					return err
				}
				item, err := pr.e.Catalog.ItemInfo(placement.ItemID)
				if err != nil {
					return err
				}
				pr.refuse("%s %s: already managed by %s", row.Config, envfs.HookWhere(row.Event, row.Matcher), item.Name)
				return nil
			}
			count, err := pr.exactIn(edit, *row)
			if err != nil {
				pr.refuse("%s: %v", row.Config, err)
				return nil
			}
			if count > 1 {
				pr.refuse("%d identical entries at %s; remove one by hand", count, envfs.HookWhere(row.Event, row.Matcher))
				return nil
			}
			if count == 1 {
				row.Active, row.Created = true, ""
				pr.pl.ops = append(pr.pl.ops, op{Kind: "claim_entry", Path: row.Config, Detail: envfs.HookWhere(row.Event, row.Matcher) + " · " + pr.item.Name + " (claimed in place)"})
				continue
			}
			out, written, created, err := envfs.InsertHookEntry(edit.cur, edit.schema, row.Event, row.Matcher, []byte(row.Entry))
			if err != nil {
				pr.refuse("%s: %v", row.Config, err)
				return nil
			}
			edit.cur = out
			row.Entry, row.Created, row.Active = string(written), created, true
			pr.pl.ops = append(pr.pl.ops, op{Kind: "insert_entry", Path: row.Config, Detail: envfs.HookWhere(row.Event, row.Matcher) + " · " + pr.item.Name + " (added)"})
		}
	}
	return nil
}

func codexChanged(before, after []byte) (int, error) {
	var previous []envfs.HookEntryAt
	var current []envfs.HookEntryAt
	var err error
	if before != nil {
		previous, err = envfs.ListHookEntries(before, envfs.HooksNested)
		if err != nil {
			return 0, err
		}
	}
	if after != nil {
		current, err = envfs.ListHookEntries(after, envfs.HooksNested)
		if err != nil {
			return 0, err
		}
	}
	type key struct {
		event        string
		group, index int
	}
	old := map[key][]byte{}
	for _, at := range previous {
		old[key{at.Event, at.Group, at.Index}] = at.Bytes
	}
	count := 0
	for _, at := range current {
		if !bytes.Equal(old[key{at.Event, at.Group, at.Index}], at.Bytes) {
			count++
		}
	}
	return count, nil
}

func (pr *hookPlanner) appendConfigOps() error {
	for _, path := range pr.order {
		edit := pr.edits[path]
		if bytes.Equal(edit.before, edit.cur) {
			continue
		}
		sha := ""
		if edit.exists {
			sum := sha256.Sum256(edit.before)
			sha = hex.EncodeToString(sum[:])
		}
		pr.pl.ops = append(pr.pl.ops, op{Kind: "config", Path: path, Content: edit.cur, Mode: edit.mode, SHA: sha, Detail: edit.tool + " hook config"})
		if edit.tool == "Codex" {
			n, err := codexChanged(edit.before, edit.cur)
			if err != nil {
				return err
			}
			if n > 0 {
				pr.pl.warnings = append(pr.pl.warnings, codexTrustWarning(path, n))
			}
		}
	}
	return nil
}

func (pr *hookPlanner) finish() (*plan, error) {
	if len(pr.refusals) > 0 {
		pr.pl.refused = strings.Join(pr.refusals, "; ")
		return pr.pl, nil
	}
	if err := pr.appendConfigOps(); err != nil {
		return nil, err
	}
	change := catalog.PlacementChange{Placement: pr.p, Entries: pr.rows}
	if change.Entries == nil {
		change.Entries = []catalog.ConfigEntry{}
	}
	pr.pl.placement = &change
	pr.pl.commit = func() error {
		_, err := pr.e.Catalog.SavePlacement(change)
		return err
	}
	return pr.pl, nil
}

func (e *Env) projectHook(action string, item catalog.ItemInfo, ws catalog.WorkspaceInfo, p catalog.Placement, activate bool) (*plan, error) {
	pr := &hookPlanner{e: e, item: item, ws: ws, p: p, edits: map[string]*configEdit{},
		pl: &plan{action: action, keys: []catalog.PlacementKey{{ItemID: item.ID, WorkspaceID: ws.ID}}}}
	if p.ID != 0 {
		rows, err := e.Catalog.ConfigEntries(p.ID)
		if err != nil {
			return nil, err
		}
		pr.rows = rows
	}
	var err error
	if activate {
		err = pr.activate()
	} else {
		err = pr.removeActive()
	}
	if err != nil {
		return nil, err
	}
	return pr.finish()
}

func retarget(command, oldResolved, newPath string) (string, bool) {
	fields := strings.Fields(command)
	changed := false
	for i, token := range fields {
		for _, path := range scriptTokens(token) {
			resolved, err := filepath.EvalSymlinks(path)
			if err != nil || resolved != oldResolved {
				continue
			}
			quote := byte(0)
			if len(token) >= 2 && (token[0] == '\'' || token[0] == '"') && token[len(token)-1] == token[0] {
				quote = token[0]
			}
			if quote != 0 {
				fields[i] = string(quote) + newPath + string(quote)
			} else {
				fields[i] = newPath
			}
			changed = true
			break
		}
	}
	return strings.Join(fields, " "), changed
}

func (e *Env) hookSourcePlan(action string, item catalog.ItemInfo, ws catalog.WorkspaceInfo, p catalog.Placement, src sourceRead) (*plan, error) {
	want, err := filepath.EvalSymlinks(src.Path)
	if err != nil {
		return nil, err
	}
	rows, err := e.Catalog.ConfigEntries(p.ID)
	if err != nil {
		return nil, err
	}
	pr := &hookPlanner{e: e, item: item, ws: ws, p: p, rows: rows, edits: map[string]*configEdit{},
		pl: &plan{action: action, keys: []catalog.PlacementKey{{ItemID: item.ID, WorkspaceID: ws.ID}}}}
	for i := range pr.rows {
		row := &pr.rows[i]
		if !row.Active || runsScript([]byte(row.Entry), want) {
			continue
		}
		target, why := e.hookTarget(row.Tool, ws)
		if why != "" {
			pr.refuse("%s", why)
			break
		}
		if row.Config != target.path {
			pr.refuse("%s is not the %s hook config", row.Config, row.Tool)
			break
		}
		var spec struct {
			Command string `json:"command"`
		}
		if err := json.Unmarshal([]byte(row.Entry), &spec); err != nil {
			pr.refuse("%s: %v", row.Config, err)
			break
		}
		old := ""
		for _, token := range scriptTokens(spec.Command) {
			if resolved, err := filepath.EvalSymlinks(token); err == nil {
				old = resolved
				break
			}
		}
		newCommand, changed := retarget(spec.Command, old, src.Path)
		if old == "" || !changed {
			pr.refuse("%s %s: cannot identify the script to retarget", row.Config, envfs.HookWhere(row.Event, row.Matcher))
			break
		}
		newEntry, err := envfs.SetHookCommand([]byte(row.Entry), newCommand)
		if err != nil {
			pr.refuse("%s: %v", row.Config, err)
			break
		}
		edit := pr.open(target)
		if edit == nil {
			break
		}
		edit.cur, err = envfs.ReplaceHookEntry(edit.cur, edit.schema, row.Event, row.Matcher, []byte(row.Entry), newEntry)
		if errors.Is(err, envfs.ErrHookEntryMissing) {
			pr.refuse("%s %s %s", row.Config, envfs.HookWhere(row.Event, row.Matcher), driftRefusal)
			break
		}
		if err != nil {
			pr.refuse("%s: %v", row.Config, err)
			break
		}
		row.Entry = string(newEntry)
		pr.pl.ops = append(pr.pl.ops, op{Kind: "replace_entry", Path: row.Config, Detail: envfs.HookWhere(row.Event, row.Matcher) + " · runs " + src.Path})
	}
	return pr.finish()
}
