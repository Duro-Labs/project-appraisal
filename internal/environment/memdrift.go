package environment

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"

	"appraisal/internal/api"
	"appraisal/internal/catalog"
	"appraisal/internal/envfs"
)

type memoryLineState struct {
	status, text string
	n            int
}

func readMemoryIndex(path string) ([]byte, bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if !info.Mode().IsRegular() {
		return nil, true, fmt.Errorf("%s is not a regular file", path)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return nil, true, err
	}
	if _, err := envfs.ParseIndex(body); err != nil {
		return nil, true, err
	}
	return body, true, nil
}

func memoryLineStatus(body []byte, exists bool, row catalog.MemoryLine) memoryLineState {
	if !exists {
		return memoryLineState{status: "missing"}
	}
	lines, _ := envfs.ParseIndex(body)
	linking := envfs.IndexLinksTo(lines, row.File)
	switch {
	case len(linking) == 0:
		return memoryLineState{status: "missing"}
	case len(linking) > 1:
		return memoryLineState{status: "duplicated"}
	case linking[0].Text != row.Line:
		return memoryLineState{status: "reworded", text: linking[0].Text, n: linking[0].N}
	}
	return memoryLineState{n: linking[0].N, text: linking[0].Text}
}

func (e *Env) memoryDrift(p catalog.Placement) ([]api.DriftFile, error) {
	out := []api.DriftFile{}
	rows, err := e.Catalog.Projections(p.ID)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if row.Type != "file" {
			continue
		}
		st, err := envfs.Stat(row.Path)
		if err != nil {
			return nil, err
		}
		switch {
		case st.Type == "absent":
			out = append(out, api.DriftFile{Path: row.Path, Status: "missing"})
		case drifted(st, "file", row.SHA, row.Mode, ""):
			out = append(out, api.DriftFile{Path: row.Path, Status: "changed"})
		}
	}
	lines, err := e.Catalog.MemoryLines(p.ID)
	if err != nil {
		return nil, err
	}
	for _, row := range lines {
		if !row.Active {
			continue
		}
		body, exists, err := readMemoryIndex(row.Index)
		if err != nil {
			out = append(out, api.DriftFile{Path: row.Index, Status: "unreadable", Detail: err.Error()})
			continue
		}
		st := memoryLineStatus(body, exists, row)
		switch st.status {
		case "":
		case "reworded":
			out = append(out, api.DriftFile{Path: row.Index, Status: "reworded", Detail: row.File + ": " + st.text})
		default:
			out = append(out, api.DriftFile{Path: row.Index, Status: st.status, Detail: row.File})
		}
	}
	slices.SortFunc(out, func(a, b api.DriftFile) int {
		if c := strings.Compare(a.Path, b.Path); c != 0 {
			return c
		}
		return strings.Compare(a.Detail, b.Detail)
	})
	return out, nil
}

func (e *Env) memoryPlannerFor(action string, item catalog.ItemInfo, ws catalog.WorkspaceInfo, p catalog.Placement) (*memoryPlanner, error) {
	pr := &memoryPlanner{e: e, item: item, ws: ws, p: p, index: map[string]*indexEdit{},
		pl: &plan{action: action, keys: []catalog.PlacementKey{{ItemID: item.ID, WorkspaceID: ws.ID}}}}
	var err error
	if pr.rows, err = e.Catalog.Projections(p.ID); err != nil {
		return nil, err
	}
	if pr.lines, err = e.Catalog.MemoryLines(p.ID); err != nil {
		return nil, err
	}
	return pr, nil
}

func blockingMemoryDrift(drift []api.DriftFile) string {
	for _, d := range drift {
		if d.Status == "unreadable" || d.Status == "duplicated" {
			return fmt.Sprintf("%s: %s %s; fix it by hand", d.Path, d.Status, d.Detail)
		}
	}
	return ""
}

func (e *Env) adoptMemoryDrift(req api.ActionRequest, item catalog.ItemInfo, ws catalog.WorkspaceInfo, p catalog.Placement) (api.ActionResult, error) {
	drift, err := e.memoryDrift(p)
	if err != nil {
		return api.ActionResult{}, err
	}
	if len(drift) == 0 {
		return e.refuse(req, "no drift to adopt")
	}
	if why := blockingMemoryDrift(drift); why != "" {
		return e.refuse(req, why)
	}
	pr, err := e.memoryPlannerFor(req.Action, item, ws, p)
	if err != nil {
		return api.ActionResult{}, err
	}
	var adopted []byte
	var adoptedMode uint32
	var keep []catalog.Projection
	unchanged := 0
	for _, row := range pr.rows {
		st, err := envfs.Stat(row.Path)
		if err != nil {
			return api.ActionResult{}, err
		}
		switch {
		case row.Type != "file":
			keep = append(keep, row)
		case st.Type == "absent":
			pr.pl.ops = append(pr.pl.ops, op{Kind: "adopt_memory", Path: row.Path, Detail: item.Name + " is gone: no longer managed here"})
		case drifted(st, "file", row.SHA, row.Mode, ""):
			if st.Type != "file" {
				return e.refuse(req, row.Path+" is not a file; fix it by hand")
			}
			body, err := os.ReadFile(row.Path)
			if err != nil {
				return api.ActionResult{}, err
			}
			if adopted != nil && string(adopted) != string(body) {
				return e.refuse(req, "the copies of "+item.Name+" differ; revert one first")
			}
			adopted, adoptedMode = body, st.Mode&0o777
			row.SHA, row.Mode = st.SHA, adoptedMode
			pr.pl.ops = append(pr.pl.ops, op{Kind: "adopt_memory", Path: row.Path, SHA: st.SHA, Detail: "save " + row.Path + " as a new version of " + item.Name})
			keep = append(keep, row)
		default:
			unchanged++
			keep = append(keep, row)
		}
	}
	if adopted != nil && unchanged > 0 {
		return e.refuse(req, "the copies of "+item.Name+" differ; revert one first")
	}
	files := 0
	for _, row := range keep {
		if row.Type == "file" {
			files++
		}
	}
	if keep == nil {
		keep = []catalog.Projection{}
	}
	pr.rows = keep
	for i := range pr.lines {
		row := &pr.lines[i]
		if !row.Active {
			continue
		}
		body, exists, err := readMemoryIndex(row.Index)
		if err != nil {
			return api.ActionResult{}, err
		}
		st := memoryLineStatus(body, exists, *row)
		sha := ""
		if exists {
			sha = shaHex(body)
		}
		switch {
		case files == 0 || st.status == "missing":
			row.Active = false
			pr.pl.ops = append(pr.pl.ops, op{Kind: "adopt_line", Path: row.Index, SHA: sha, Detail: "index line for " + row.File + ": no longer managed"})
		case st.status == "reworded":
			row.Line, row.After = st.text, lineBefore(body, st.n)
			pr.pl.ops = append(pr.pl.ops, op{Kind: "adopt_line", Path: row.Index, SHA: sha, Detail: "index line for " + row.File + ": keep the current text"})
		}
	}
	if files == 0 {
		pr.p.State = "inactive"
	}
	pl, err := pr.finish()
	if err != nil || pl.refused != "" {
		return e.finishOrErr(pl, req, err)
	}
	if adopted != nil {
		pl.ops = append([]op{{Kind: "save_version", Path: item.Name, Detail: "save the session's edit as a new version of " + item.Name}}, pl.ops...)
		pl.commit = func() error {
			src, err := e.Catalog.AddSource(catalog.Source{Kind: "adopt", Label: "adopted drift", Host: e.Host})
			if err != nil {
				return err
			}
			ref, err := e.Catalog.PutVersion(catalog.NewVersion{Key: item.Key, Kind: item.Kind, Name: item.Name, Tools: item.Tools,
				Files: []catalog.File{{Path: item.Name, Mode: adoptedMode, Content: adopted}}, Origin: catalog.Origin{SourceID: src, Path: item.Name, Workspace: ws.Key}})
			if err != nil {
				return err
			}
			pl.placement.Placement.VersionID = ref.VersionID
			_, err = e.Catalog.SavePlacement(*pl.placement)
			return err
		}
	}
	return e.finish(pl, req)
}

func (e *Env) finishOrErr(pl *plan, req api.ActionRequest, err error) (api.ActionResult, error) {
	if err != nil {
		return api.ActionResult{}, err
	}
	return e.finish(pl, req)
}

func (e *Env) revertMemoryDrift(req api.ActionRequest, item catalog.ItemInfo, ws catalog.WorkspaceInfo, p catalog.Placement) (api.ActionResult, error) {
	drift, err := e.memoryDrift(p)
	if err != nil {
		return api.ActionResult{}, err
	}
	if len(drift) == 0 {
		return e.refuse(req, "no drift to revert")
	}
	if why := blockingMemoryDrift(drift); why != "" {
		return e.refuse(req, why)
	}
	pr, err := e.memoryPlannerFor(req.Action, item, ws, p)
	if err != nil {
		return api.ActionResult{}, err
	}
	file, ok := pr.version()
	if !ok {
		pl, err := pr.finish()
		return e.finishOrErr(pl, req, err)
	}
	for _, row := range pr.rows {
		if row.Type != "file" {
			continue
		}
		st, err := envfs.Stat(row.Path)
		if err != nil {
			return api.ActionResult{}, err
		}
		if st.Type == "absent" || drifted(st, "file", row.SHA, row.Mode, "") {
			sha := ""
			if st.Type != "absent" {
				sha = st.SHA
			}
			pr.fileOps = append(pr.fileOps, op{Kind: "memory_file", Path: row.Path, Content: file.Content, Mode: file.Mode, SHA: sha, Detail: "Claude memory (reverted)"})
		}
	}
	for i := range pr.lines {
		row := &pr.lines[i]
		if !row.Active {
			continue
		}
		edit := pr.openIndex(row.Index)
		if edit == nil {
			continue
		}
		st := memoryLineStatus(edit.cur, edit.exists, *row)
		switch st.status {
		case "reworded":
			out, err := envfs.ReplaceIndexLine(edit.cur, row.File, row.Line)
			if err != nil {
				pr.refuse("%s: %v", row.Index, err)
				continue
			}
			edit.cur = out
			edit.details = append(edit.details, "index line for "+row.File+" (reverted)")
		case "missing":
			out, _, err := envfs.InsertIndexLine(edit.cur, row.Line, row.After)
			if err != nil {
				pr.refuse("%s: %v", row.Index, err)
				continue
			}
			edit.cur = out
			edit.details = append(edit.details, "index line for "+row.File+" (added back)")
		}
	}
	pl, err := pr.finish()
	return e.finishOrErr(pl, req, err)
}
