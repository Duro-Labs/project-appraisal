package environment

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"appraisal/internal/api"
	"appraisal/internal/catalog"
	"appraisal/internal/envfs"
)

func hookScripts(entry string) []string {
	var value struct {
		Command string `json:"command"`
	}
	if json.Unmarshal([]byte(entry), &value) != nil {
		return nil
	}
	var out []string
	for _, path := range scriptTokens(value.Command) {
		if resolved, err := filepath.EvalSymlinks(path); err == nil {
			out = append(out, resolved)
		}
	}
	return out
}

func compactEntry(entry []byte) []byte {
	var b bytes.Buffer
	if json.Compact(&b, entry) != nil {
		return nil
	}
	return b.Bytes()
}

func hookEntryCandidates(entries []envfs.HookEntryAt, row catalog.ConfigEntry) []envfs.HookEntryAt {
	want := compactEntry([]byte(row.Entry))
	scripts := hookScripts(row.Entry)
	var out []envfs.HookEntryAt
	for _, at := range entries {
		if at.Event != row.Event || at.Matcher != row.Matcher {
			continue
		}
		same := bytes.Equal(compactEntry(at.Bytes), want)
		runs := slices.ContainsFunc(scripts, func(script string) bool { return runsScript(at.Bytes, script) })
		if same || runs {
			out = append(out, at)
		}
	}
	return out
}

func hookEntryStatus(entries []envfs.HookEntryAt, row catalog.ConfigEntry) string {
	candidates := hookEntryCandidates(entries, row)
	if len(candidates) > 1 {
		return "duplicated"
	}
	if len(candidates) == 0 {
		return "missing"
	}
	at := candidates[0]
	if bytes.Equal(at.Bytes, []byte(row.Entry)) {
		return ""
	}
	if bytes.Equal(compactEntry(at.Bytes), compactEntry([]byte(row.Entry))) {
		return "reformatted"
	}
	return "changed"
}

func (e *Env) readHookConfig(path string) ([]envfs.HookEntryAt, bool, error) {
	if info, err := os.Lstat(filepath.Dir(path)); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return nil, false, fmt.Errorf("%s is linked", filepath.Dir(path))
	}
	if link, target, ok := e.linkedOnTheWay(filepath.Dir(path)); ok {
		return nil, false, fmt.Errorf("%s linked to %s", link, target)
	}
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, false, fmt.Errorf("%s is linked", path)
	}
	if !info.Mode().IsRegular() {
		return nil, false, fmt.Errorf("%s is not a file", path)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return nil, false, err
	}
	entries, err := envfs.ListHookEntries(body, envfs.HooksNested)
	return entries, true, err
}

func (e *Env) hookDrift(p catalog.Placement) ([]api.DriftFile, error) {
	rows, err := e.Catalog.ConfigEntries(p.ID)
	if err != nil {
		return nil, err
	}
	type config struct {
		entries []envfs.HookEntryAt
		exists  bool
		err     error
	}
	opened := map[string]config{}
	out := []api.DriftFile{}
	for _, row := range rows {
		if !row.Active {
			continue
		}
		current, ok := opened[row.Config]
		if !ok {
			current.entries, current.exists, current.err = e.readHookConfig(row.Config)
			opened[row.Config] = current
			if current.err != nil {
				out = append(out, api.DriftFile{Path: row.Config, Status: "unreadable", Detail: current.err.Error()})
				continue
			}
		}
		if current.err != nil {
			continue
		}
		where := envfs.HookWhere(row.Event, row.Matcher)
		if !current.exists {
			out = append(out, api.DriftFile{Path: row.Config, Status: "missing", Detail: where})
			continue
		}
		if status := hookEntryStatus(current.entries, row); status != "" {
			out = append(out, api.DriftFile{Path: row.Config, Status: status, Detail: where})
		}
	}
	slices.SortFunc(out, func(a, b api.DriftFile) int {
		if a.Path != b.Path {
			return strings.Compare(a.Path, b.Path)
		}
		return strings.Compare(a.Detail, b.Detail)
	})
	return out, nil
}

func (e *Env) adoptHookDrift(req api.ActionRequest, item catalog.ItemInfo, ws catalog.WorkspaceInfo, p catalog.Placement) (api.ActionResult, error) {
	drift, err := e.hookDrift(p)
	if err != nil {
		return api.ActionResult{}, err
	}
	if len(drift) == 0 {
		return e.refuse(req, "no drift to adopt")
	}
	for _, d := range drift {
		if d.Status == "unreadable" {
			return e.refuse(req, d.Path+": "+d.Detail)
		}
		if d.Status == "duplicated" {
			return e.refuse(req, d.Path+": "+d.Detail+"; remove the duplicate entry by hand")
		}
	}
	rows, err := e.Catalog.ConfigEntries(p.ID)
	if err != nil {
		return api.ActionResult{}, err
	}
	pl := &plan{action: req.Action, keys: []catalog.PlacementKey{{ItemID: item.ID, WorkspaceID: ws.ID}}}
	opened := map[string][]envfs.HookEntryAt{}
	for i := range rows {
		row := &rows[i]
		if !row.Active {
			continue
		}
		entries, ok := opened[row.Config]
		if !ok {
			entries, _, err = e.readHookConfig(row.Config)
			if err != nil {
				return api.ActionResult{}, err
			}
			opened[row.Config] = entries
		}
		status := hookEntryStatus(entries, *row)
		if status == "" {
			continue
		}
		if status == "missing" {
			row.Active = false
		} else {
			candidates := hookEntryCandidates(entries, *row)
			if len(candidates) != 1 {
				return e.refuse(req, fmt.Sprintf("pick by hand: %d entries at %s run %s", len(candidates), envfs.HookWhere(row.Event, row.Matcher), strings.Join(hookScripts(row.Entry), ", ")))
			}
			row.Entry = string(candidates[0].Bytes)
		}
		pl.ops = append(pl.ops, op{Kind: "adopt_entry", Path: row.Config, Detail: envfs.HookWhere(row.Event, row.Matcher) + " · " + item.Name})
	}
	if !slices.ContainsFunc(rows, func(row catalog.ConfigEntry) bool { return row.Active }) {
		p.State = "inactive"
	}
	change := catalog.PlacementChange{Placement: p, Entries: rows}
	pl.placement = &change
	pl.commit = func() error { _, err := e.Catalog.SavePlacement(change); return err }
	return e.finish(pl, req)
}

func removeDuplicateHookEntry(src []byte, at envfs.HookEntryAt) ([]byte, error) {
	d, err := envfs.ParseJSON(src)
	if err != nil {
		return nil, err
	}
	_, hooks := d.Member(d.Root, "hooks")
	_, event := d.Member(hooks, at.Event)
	_, entries := d.Member(event.Elems[at.Group], "hooks")
	out := d.RemoveElem(entries, at.Index)
	if _, err := envfs.ListHookEntries(out, envfs.HooksNested); err != nil {
		return nil, err
	}
	return out, nil
}

func (e *Env) revertHookDrift(req api.ActionRequest, item catalog.ItemInfo, ws catalog.WorkspaceInfo, p catalog.Placement) (api.ActionResult, error) {
	rows, err := e.Catalog.ConfigEntries(p.ID)
	if err != nil {
		return api.ActionResult{}, err
	}
	pr := &hookPlanner{e: e, item: item, ws: ws, p: p, rows: rows, edits: map[string]*configEdit{},
		pl: &plan{action: req.Action, keys: []catalog.PlacementKey{{ItemID: item.ID, WorkspaceID: ws.ID}}}}
	for i := range pr.rows {
		row := &pr.rows[i]
		if !row.Active {
			continue
		}
		target, why := e.hookTarget(row.Tool, ws)
		if why != "" {
			return e.refuse(req, why)
		}
		edit := pr.open(target)
		if edit == nil {
			if len(pr.refusals) > 0 {
				return e.refuse(req, row.Config+": "+pr.refusals[0]+"; fix the file by hand")
			}
			return api.ActionResult{}, errors.New("hook config unavailable")
		}
		var entries []envfs.HookEntryAt
		if edit.cur != nil {
			entries, err = envfs.ListHookEntries(edit.cur, edit.schema)
			if err != nil {
				return api.ActionResult{}, err
			}
		}
		status := hookEntryStatus(entries, *row)
		where := envfs.HookWhere(row.Event, row.Matcher) + " · " + item.Name
		switch status {
		case "":
			continue
		case "missing":
			var written []byte
			var created string
			edit.cur, written, created, err = envfs.InsertHookEntry(edit.cur, edit.schema, row.Event, row.Matcher, []byte(row.Entry))
			if err == nil {
				row.Entry, row.Created = string(written), created
				pr.pl.ops = append(pr.pl.ops, op{Kind: "insert_entry", Path: row.Config, Detail: where + " (added)"})
			}
		case "changed", "reformatted":
			candidates := hookEntryCandidates(entries, *row)
			if len(candidates) != 1 {
				return e.refuse(req, fmt.Sprintf("pick by hand: %d entries at %s", len(candidates), where))
			}
			edit.cur, err = envfs.ReplaceHookEntry(edit.cur, edit.schema, row.Event, row.Matcher, candidates[0].Bytes, []byte(row.Entry))
			if err == nil {
				pr.pl.ops = append(pr.pl.ops, op{Kind: "replace_entry", Path: row.Config, Detail: where})
			}
		case "duplicated":
			candidates := hookEntryCandidates(entries, *row)
			keep := 0
			for j, at := range candidates {
				if bytes.Equal(at.Bytes, []byte(row.Entry)) {
					keep = j
					break
				}
			}
			for j := len(candidates) - 1; j >= 0; j-- {
				if j == keep {
					continue
				}
				edit.cur, err = removeDuplicateHookEntry(edit.cur, candidates[j])
				if err != nil {
					break
				}
				pr.pl.ops = append(pr.pl.ops, op{Kind: "remove_entry", Path: row.Config, Detail: where})
			}
			if err == nil {
				current, listErr := envfs.ListHookEntries(edit.cur, edit.schema)
				if listErr != nil {
					return api.ActionResult{}, listErr
				}
				remaining := hookEntryCandidates(current, *row)
				if len(remaining) == 1 && !bytes.Equal(remaining[0].Bytes, []byte(row.Entry)) {
					edit.cur, err = envfs.ReplaceHookEntry(edit.cur, edit.schema, row.Event, row.Matcher, remaining[0].Bytes, []byte(row.Entry))
					if err == nil {
						pr.pl.ops = append(pr.pl.ops, op{Kind: "replace_entry", Path: row.Config, Detail: where})
					}
				}
			}
		}
		if err != nil {
			pr.refuse("%s: %v", row.Config, err)
			pl, finishErr := pr.finish()
			if finishErr != nil {
				return api.ActionResult{}, finishErr
			}
			return e.finish(pl, req)
		}
	}
	pl, err := pr.finish()
	if err != nil {
		return api.ActionResult{}, err
	}
	return e.finish(pl, req)
}
