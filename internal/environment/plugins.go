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

const localSettings = "settings.local.json"

type settingsTarget struct {
	path, workspace, gitCommon, pattern string
}

type settingsEdit struct {
	path, tool    string
	exists, mkdir bool
	mode          uint32
	before, cur   []byte
}

type settingsPlanner struct {
	e        *Env
	pl       *plan
	label    string
	self     catalog.SettingOwnerRef
	edits    map[string]*settingsEdit
	order    []string
	refusals []string
}

func newSettingsPlanner(e *Env, pl *plan, label string, self catalog.SettingOwnerRef) *settingsPlanner {
	return &settingsPlanner{e: e, pl: pl, label: label, self: self, edits: map[string]*settingsEdit{}}
}

func (sp *settingsPlanner) refuse(format string, args ...any) {
	sp.refusals = append(sp.refusals, fmt.Sprintf(format, args...))
}

func (sp *settingsPlanner) open(path, tool string) *settingsEdit {
	if edit := sp.edits[path]; edit != nil {
		return edit
	}
	dir := filepath.Dir(path)
	if link, dest, ok := sp.e.linkedOnTheWay(dir); ok {
		sp.refuse("%s linked to %s: take over or unlink first", link, dest)
		return nil
	}
	edit := &settingsEdit{path: path, tool: tool, mode: 0o644}
	info, err := os.Lstat(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		edit.mkdir = true
	case err != nil:
		sp.refuse("%s: %v", dir, err)
		return nil
	case info.Mode()&os.ModeSymlink != 0:
		link, _ := os.Readlink(dir)
		sp.refuse("%s linked to %s: take over or unlink first", dir, link)
		return nil
	case !info.IsDir():
		sp.refuse("%s is not a folder", dir)
		return nil
	}
	if !edit.mkdir {
		info, err := os.Lstat(path)
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			sp.refuse("%s: %v", path, err)
			return nil
		case info.Mode()&os.ModeSymlink != 0:
			link, _ := os.Readlink(path)
			sp.refuse("%s linked to %s: take over or unlink first", path, link)
			return nil
		case !info.Mode().IsRegular():
			sp.refuse("%s is not a file", path)
			return nil
		default:
			body, err := os.ReadFile(path)
			if err != nil {
				sp.refuse("%s: %v", path, err)
				return nil
			}
			for _, setting := range []string{"enabledPlugins", "skillOverrides", "claudeMdExcludes"} {
				if _, err := envfs.ListSettingMembers(body, setting); err != nil {
					sp.refuse("%s: %v", path, err)
					return nil
				}
			}
			edit.exists, edit.mode, edit.before, edit.cur = true, uint32(info.Mode().Perm()), body, bytes.Clone(body)
		}
	}
	sp.edits[path] = edit
	sp.order = append(sp.order, path)
	return edit
}

func where(row catalog.SettingEntry) string { return row.Setting + " · " + row.Key }

func (sp *settingsPlanner) ownerName(ref catalog.SettingOwnerRef) (string, error) {
	itemID := int64(0)
	kind := "placement"
	if ref.ExclusionID != 0 {
		x, err := sp.e.Catalog.ExclusionByID(ref.ExclusionID)
		if err != nil {
			return "", err
		}
		itemID, kind = x.ItemID, "exclusion"
	} else {
		p, err := sp.e.Catalog.PlacementByID(ref.PlacementID)
		if err != nil {
			return "", err
		}
		itemID = p.ItemID
	}
	item, err := sp.e.Catalog.ItemInfo(itemID)
	if err != nil {
		return "", err
	}
	return kind + " of " + item.Name, nil
}

func memberValue(src []byte, setting, key string) ([]byte, bool, error) {
	members, err := envfs.ListSettingMembers(src, setting)
	if err != nil {
		return nil, false, err
	}
	for _, m := range members {
		if m.Key == key {
			return m.Value, true, nil
		}
	}
	return nil, false, nil
}

func compactValue(value []byte) string {
	var out bytes.Buffer
	if json.Compact(&out, value) != nil {
		return string(value)
	}
	return out.String()
}

// add owns row's member, claiming it in place when the file already holds that value.
func (sp *settingsPlanner) add(row *catalog.SettingEntry) error {
	owner, err := sp.e.Catalog.SettingOwner(row.Config, row.Setting, row.Key)
	if err != nil && !errors.Is(err, catalog.ErrNotFound) {
		return err
	}
	if err == nil && owner != sp.self {
		name, err := sp.ownerName(owner)
		if err != nil {
			return err
		}
		sp.refuse("%s %s: already managed by the %s", row.Config, where(*row), name)
		return nil
	}
	edit := sp.open(row.Config, row.Tool)
	if edit == nil {
		return nil
	}
	current, found, err := memberValue(edit.cur, row.Setting, row.Key)
	if err != nil {
		sp.refuse("%s: %v", row.Config, err)
		return nil
	}
	if found {
		if compactValue(current) != compactValue([]byte(row.Value)) {
			sp.refuse("%s sets %s to %s by hand; adopt or remove it first", row.Config, where(*row), current)
			return nil
		}
		row.Value, row.Created, row.Active = string(current), "", true
		sp.pl.ops = append(sp.pl.ops, op{Kind: "claim_setting", Path: row.Config, Detail: where(*row) + sp.owner(*row) + " (claimed in place)"})
		return nil
	}
	out, created, err := envfs.SetSettingMember(edit.cur, row.Setting, row.Key, []byte(row.Value))
	if err != nil {
		sp.refuse("%s: %v", row.Config, err)
		return nil
	}
	value, _, _ := memberValue(out, row.Setting, row.Key)
	edit.cur = out
	row.Value, row.Created, row.Active = string(value), created, true
	sp.pl.ops = append(sp.pl.ops, op{Kind: "insert_setting", Path: row.Config, Detail: where(*row) + " = " + string(value) + sp.owner(*row)})
	return nil
}

func (sp *settingsPlanner) remove(row *catalog.SettingEntry) {
	edit := sp.open(row.Config, row.Tool)
	if edit == nil {
		return
	}
	if edit.cur == nil {
		sp.refuse("%s %s %s", row.Config, where(*row), driftRefusal)
		return
	}
	out, err := envfs.RemoveSettingMember(edit.cur, row.Setting, row.Key, []byte(row.Value), row.Created)
	if errors.Is(err, envfs.ErrSettingMissing) {
		sp.refuse("%s %s %s", row.Config, where(*row), driftRefusal)
		return
	}
	if err != nil {
		sp.refuse("%s: %v", row.Config, err)
		return
	}
	edit.cur = out
	row.Active = false
	sp.pl.ops = append(sp.pl.ops, op{Kind: "remove_setting", Path: row.Config, Detail: where(*row) + sp.owner(*row) + " (removed)"})
}

func onlyEntry(dir, name string) bool {
	entries, err := os.ReadDir(dir)
	return err == nil && len(entries) == 1 && entries[0].Name() == name
}

func (sp *settingsPlanner) configOps() {
	var tail []op
	for _, path := range sp.order {
		edit := sp.edits[path]
		if bytes.Equal(edit.before, edit.cur) {
			continue
		}
		sha := ""
		if edit.exists {
			sum := sha256.Sum256(edit.before)
			sha = hex.EncodeToString(sum[:])
		}
		if edit.mkdir {
			sp.pl.ops = append(sp.pl.ops, op{Kind: "mkdir", Path: filepath.Dir(path)})
		}
		sp.pl.ops = append(sp.pl.ops, op{Kind: "config", Path: path, Content: edit.cur, Mode: edit.mode, SHA: sha, Detail: edit.tool + " settings"})
		if edit.cur == nil && onlyEntry(filepath.Dir(path), filepath.Base(path)) {
			tail = append(tail, op{Kind: "rmdir", Path: filepath.Dir(path)})
		}
	}
	sp.pl.ops = append(sp.pl.ops, tail...)
}

// projectTargets lists <path>/.claude/settings.local.json for every worktree path of ws.
func (sp *settingsPlanner) projectTargets(ws catalog.WorkspaceInfo) ([]settingsTarget, error) {
	var out []settingsTarget
	for _, path := range slices.Sorted(slices.Values(ws.Paths)) {
		if info, err := os.Stat(path); err != nil || !info.IsDir() {
			sp.pl.warnings = append(sp.pl.warnings, fmt.Sprintf("workspace path %s is missing; skipped", path))
			continue
		}
		t := settingsTarget{path: filepath.Join(path, ".claude", localSettings), workspace: path}
		checkout, gitCommon, ok := scan.Checkout(t.path)
		if ok {
			rel, err := filepath.Rel(checkout, t.path)
			if err != nil {
				return nil, err
			}
			rel = filepath.ToSlash(rel)
			tracked, err := sp.e.git(checkout, "ls-files", "--", rel)
			if err != nil {
				return nil, fmt.Errorf("git ls-files in %s: %w", checkout, err)
			}
			if strings.TrimSpace(string(tracked)) != "" {
				sp.refuse("%s is tracked in git in %s", rel, path)
				continue
			}
			t.gitCommon, t.pattern = gitCommon, "/"+rel
		}
		out = append(out, t)
	}
	if len(out) == 0 && len(sp.refusals) == 0 {
		sp.refuse("%s has no workspace path on disk", ws.Name)
	}
	return out, nil
}

func (sp *settingsPlanner) ignoredElsewhere(t settingsTarget, mine []catalog.Exclude) bool {
	if t.gitCommon == "" {
		return true
	}
	if slices.Contains(mine, catalog.Exclude{GitCommon: t.gitCommon, Pattern: t.pattern}) {
		return false
	}
	checkout, _, _ := scan.Checkout(t.path)
	_, err := sp.e.git(checkout, "check-ignore", "-q", "--", strings.TrimPrefix(t.pattern, "/"))
	return err == nil
}

// excludes keeps a /.claude/settings.local.json line for each target file this owner created.
func (sp *settingsPlanner) excludes(targets []settingsTarget, rows []catalog.SettingEntry, mine []catalog.Exclude) ([]catalog.Exclude, error) {
	desired := map[string][]string{}
	out := []catalog.Exclude{}
	for _, t := range targets {
		created := slices.ContainsFunc(rows, func(r catalog.SettingEntry) bool {
			return r.Active && r.Config == t.path && r.Created == "file"
		})
		if !created || sp.ignoredElsewhere(t, mine) {
			continue
		}
		desired[t.gitCommon] = append(desired[t.gitCommon], t.pattern)
		out = append(out, catalog.Exclude{GitCommon: t.gitCommon, Pattern: t.pattern})
	}
	have := map[string][]string{}
	for _, ex := range mine {
		have[ex.GitCommon] = append(have[ex.GitCommon], ex.Pattern)
	}
	var commons []string
	for gc := range desired {
		commons = append(commons, gc)
	}
	for gc := range have {
		commons = append(commons, gc)
	}
	slices.Sort(commons)
	for _, gc := range slices.Compact(commons) {
		all, err := sp.e.Catalog.ExcludePatterns(gc)
		if err != nil {
			return nil, err
		}
		lines := []string{}
		for _, pattern := range all {
			if !slices.Contains(have[gc], pattern) {
				lines = append(lines, pattern)
			}
		}
		lines = append(lines, desired[gc]...)
		slices.Sort(lines)
		lines = slices.Compact(lines)
		file := filepath.Join(gc, "info", "exclude")
		current, err := readBlock(file)
		if err != nil {
			return nil, err
		}
		if !slices.Equal(current, lines) {
			sp.pl.ops = append(sp.pl.ops, op{Kind: "exclude", Path: file, Lines: lines, Detail: strings.Join(lines, " ")})
		}
	}
	return out, nil
}

func (sp *settingsPlanner) refused() bool {
	if len(sp.refusals) == 0 {
		return false
	}
	sp.pl.refused = strings.Join(sp.refusals, "; ")
	return true
}

func installedPlugin(claudeHome, id string) bool {
	return slices.ContainsFunc(scan.InstalledPlugins(claudeHome), func(p scan.Plugin) bool { return p.Key == id })
}

func defaultsOn(claudeHome, id string) bool {
	name, market, ok := strings.Cut(id, "@")
	if !ok {
		return false
	}
	var known map[string]struct {
		InstallLocation string `json:"installLocation"`
	}
	body, err := os.ReadFile(filepath.Join(claudeHome, "plugins", "known_marketplaces.json"))
	if err != nil || json.Unmarshal(body, &known) != nil || known[market].InstallLocation == "" {
		return false
	}
	var manifest struct {
		Plugins []struct {
			Name           string `json:"name"`
			DefaultEnabled *bool  `json:"defaultEnabled"`
		} `json:"plugins"`
	}
	body, err = os.ReadFile(filepath.Join(known[market].InstallLocation, ".claude-plugin", "marketplace.json"))
	if err != nil || json.Unmarshal(body, &manifest) != nil {
		return false
	}
	for _, p := range manifest.Plugins {
		if p.Name == name && p.DefaultEnabled != nil {
			return *p.DefaultEnabled
		}
	}
	return false
}

func (e *Env) projectPlugin(action string, item catalog.ItemInfo, ws catalog.WorkspaceInfo, p catalog.Placement, activate bool) (*plan, error) {
	pl := &plan{action: action, keys: []catalog.PlacementKey{{ItemID: item.ID, WorkspaceID: ws.ID}}}
	sp := newSettingsPlanner(e, pl, item.Name, catalog.SettingOwnerRef{PlacementID: p.ID})
	var mine []catalog.SettingEntry
	var excludes []catalog.Exclude
	if p.ID != 0 {
		var err error
		if mine, err = e.Catalog.SettingEntries(p.ID); err != nil {
			return nil, err
		}
		if excludes, err = e.Catalog.Excludes(p.ID); err != nil {
			return nil, err
		}
	}
	scope := "project"
	if ws.Global {
		scope = "global"
	}
	var targets []settingsTarget
	if activate {
		for _, tool := range p.Tools {
			if c := capability(tool, "plugin", scope, "activate"); !c.Supported {
				sp.refuse("%s: %s", tool, c.Reason)
			}
		}
		if !installedPlugin(e.Homes.Claude, item.Name) {
			sp.refuse("%s is not installed: install it in Claude first", item.Name)
		}
		if sp.refused() {
			return pl, nil
		}
		if ws.Global {
			targets = []settingsTarget{{path: filepath.Join(e.Homes.Claude, "settings.json")}}
		} else {
			var err error
			if targets, err = sp.projectTargets(ws); err != nil {
				return nil, err
			}
		}
	} else if defaultsOn(e.Homes.Claude, item.Name) && slices.ContainsFunc(mine, func(r catalog.SettingEntry) bool { return r.Active }) {
		sp.refuse("%s defaults to on: removing its key would leave it on; exclude it per project instead", item.Name)
	}
	rows, err := sp.sync(mine, targets, activate, func(t settingsTarget) catalog.SettingEntry {
		return catalog.SettingEntry{Tool: "Claude", Config: t.path, Setting: "enabledPlugins", Key: item.Name, Value: "true"}
	})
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
	change := catalog.PlacementChange{Placement: p, Settings: rows, Excludes: excl}
	pl.placement = &change
	pl.commit = func() error {
		_, err := e.Catalog.SavePlacement(change)
		return err
	}
	return pl, nil
}

// sync keeps the owner's verified rows for targets, removes the rest and adds a row per uncovered target.
func (sp *settingsPlanner) sync(mine []catalog.SettingEntry, targets []settingsTarget, activate bool, want func(settingsTarget) catalog.SettingEntry) ([]catalog.SettingEntry, error) {
	var rows []catalog.SettingEntry
	for i := range mine {
		row := mine[i]
		if !row.Active {
			continue
		}
		if activate && slices.ContainsFunc(targets, func(t settingsTarget) bool { return t.path == row.Config }) {
			edit := sp.open(row.Config, row.Tool)
			if edit == nil {
				return rows, nil
			}
			current, found, err := memberValue(edit.cur, row.Setting, row.Key)
			if err != nil || !found || compactValue(current) != compactValue([]byte(row.Value)) {
				sp.refuse("%s %s %s", row.Config, where(row), driftRefusal)
				return rows, nil
			}
			rows = append(rows, row)
			continue
		}
		sp.remove(&row)
	}
	for _, t := range targets {
		if slices.ContainsFunc(rows, func(r catalog.SettingEntry) bool { return r.Config == t.path }) {
			continue
		}
		row := want(t)
		if err := sp.add(&row); err != nil {
			return nil, err
		}
		if row.Active {
			rows = append(rows, row)
		}
	}
	return rows, nil
}

func (sp *settingsPlanner) owner(row catalog.SettingEntry) string {
	if sp.label == row.Key {
		return ""
	}
	return " · " + sp.label
}
