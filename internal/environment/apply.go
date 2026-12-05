package environment

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"appraisal/internal/api"
	"appraisal/internal/catalog"
	"appraisal/internal/envfs"
	"appraisal/internal/ingest"
)

func (e *Env) apply(p *plan, req api.ActionRequest, res api.ActionResult) (api.ActionResult, error) {
	unlock, err := e.lockActions()
	if errors.Is(err, errActionRunning) {
		res.Refused = err.Error()
		return res, nil
	}
	if err != nil {
		return api.ActionResult{}, err
	}
	defer unlock()
	if e.beforeApply != nil {
		if err := e.beforeApply(); err != nil {
			return api.ActionResult{}, err
		}
	}
	stops, err := e.stops(p)
	if err != nil {
		return api.ActionResult{}, err
	}
	for _, o := range p.ops {
		if why := e.removalRefusal(p, o, stops); why != "" {
			res.Refused = why
			return res, nil
		}
	}
	snap, err := e.Catalog.SnapshotPlacements(p.keys, p.workspaces)
	if err != nil {
		return api.ActionResult{}, err
	}
	if err := e.Catalog.SnapshotSources(&snap, p.sourceIDs); err != nil {
		return api.ActionResult{}, err
	}
	run, err := e.Backups.Begin(p.action, req, snap)
	if err != nil {
		return api.ActionResult{}, err
	}
	fail := func(err error) (api.ActionResult, error) {
		if aerr := run.Abort(); aerr != nil {
			return api.ActionResult{}, errors.Join(err, aerr)
		}
		return api.ActionResult{}, err
	}
	for i, o := range p.ops {
		guarded := o.Kind == "remove_tree" && (p.action == api.ActionTakeOver || p.action == "dissolve-sets")
		if guarded && e.opHook != nil {
			if err := e.opHook(i, o); err != nil {
				return fail(fmt.Errorf("%s %s: %w", o.Kind, o.Path, err))
			}
		}
		if why := e.removalRefusal(p, o, stops); why != "" {
			if err := run.Abort(); err != nil {
				return api.ActionResult{}, err
			}
			res.Refused = why
			return res, nil
		}
		if err := e.refuseLinked(o, stops); err != nil {
			return fail(err)
		}
		if !catalogOnly[o.Kind] {
			if err := run.Keep(o.Path); err != nil {
				return fail(fmt.Errorf("back up %s: %w", o.Path, err))
			}
		}
		if !guarded && e.opHook != nil {
			if err := e.opHook(i, o); err != nil {
				return fail(fmt.Errorf("%s %s: %w", o.Kind, o.Path, err))
			}
		}
		if err := e.refuseLinked(o, stops); err != nil {
			return fail(err)
		}
		warning, err := execute(o)
		if errors.Is(err, errChangedSincePlan) && !catalogOnly[o.Kind] {
			if rerr := run.Release(o.Path); rerr != nil {
				err = errors.Join(err, rerr)
			}
		}
		if err != nil {
			return fail(fmt.Errorf("%s %s: %w", o.Kind, o.Path, err))
		}
		if warning != "" {
			res.Warnings = append(res.Warnings, warning)
		}
	}
	if p.commit != nil {
		if err := p.commit(); err != nil {
			return fail(fmt.Errorf("save placement: %w", err))
		}
	}
	if err := run.Finish(); err != nil {
		return fail(fmt.Errorf("finish backup %s: %w", run.ID, err))
	}
	res.Run, res.BackupDir = run.ID, run.Dir
	return res, nil
}

func (e *Env) removalRefusal(p *plan, o op, stops []string) string {
	if o.Kind != "remove_tree" {
		return ""
	}
	if p.action != api.ActionTakeOver && p.action != "dissolve-sets" {
		return ""
	}
	if err := e.refuseLinked(o, stops); err != nil {
		return err.Error()
	}
	info, err := os.Lstat(o.Path)
	if err != nil || !info.IsDir() {
		return fmt.Sprintf("%s changed since planning; left in place", o.Path)
	}
	if p.action == "dissolve-sets" {
		return ""
	}
	if holdsSkippedEntries(o.Path) {
		return fmt.Sprintf("%s changed since planning; left in place", o.Path)
	}
	files, notes, err := ingest.SkillFiles(filepath.Join(o.Path, "SKILL.md"))
	if err != nil || len(notes) > 0 || catalog.Digest(files) != o.SHA {
		return fmt.Sprintf("%s changed since planning; left in place", o.Path)
	}
	return ""
}

var changesPath = map[string]bool{"mkdir": true, "write": true, "replace": true, "link": true, "remove": true, "rmdir": true, "remove_tree": true, "copy_in": true, "config": true, "memory_file": true, "memory_index": true}

var errChangedSincePlan = errors.New("changed since planning")

func (e *Env) stops(p *plan) ([]string, error) {
	stops := append([]string{}, p.stops...)
	ids := append([]int64{}, p.workspaces...)
	for _, k := range p.keys {
		ids = append(ids, k.WorkspaceID)
	}
	for _, id := range ids {
		ws, err := e.Catalog.WorkspaceInfo(id)
		if err != nil {
			return nil, err
		}
		stops = append(stops, ws.Paths...)
	}
	return stops, nil
}

func (e *Env) refuseLinked(o op, stops []string) error {
	if !changesPath[o.Kind] {
		return nil
	}
	if o.Kind == "config" || o.Kind == "memory_file" || o.Kind == "memory_index" {
		parent := filepath.Dir(o.Path)
		if info, err := os.Lstat(parent); err == nil && info.Mode()&os.ModeSymlink != 0 {
			target, _ := os.Readlink(parent)
			return fmt.Errorf("%s %s: %s linked to %s: take over or unlink first", o.Kind, o.Path, parent, target)
		}
	}
	if link, target, ok := e.linkedOnTheWay(filepath.Dir(o.Path), stops...); ok {
		return fmt.Errorf("%s %s: %s linked to %s: take over or unlink first", o.Kind, o.Path, link, target)
	}
	return nil
}

func execute(o op) (string, error) {
	switch o.Kind {
	case "mkdir":
		return "", os.Mkdir(o.Path, 0o755)
	case "write", "replace":
		if err := clearPath(o.Path, true); err != nil {
			return "", err
		}
		return "", envfs.WriteFile(o.Path, o.Content, o.Mode)
	case "link":
		if err := clearPath(o.Path, false); err != nil {
			return "", err
		}
		return "", envfs.WriteLink(o.Path, o.Link)
	case "remove":
		return "", os.Remove(o.Path)
	case "config", "memory_file", "memory_index":
		return "", writeChecked(o)
	case "claim_memory", "claim_line", "adopt_memory", "adopt_line":
		return "", checkUnchanged(o)
	case "rmdir":
		err := os.Remove(o.Path)
		if errors.Is(err, fs.ErrExist) {
			return fmt.Sprintf("left %s: it holds files the application did not write", o.Path), nil
		}
		return "", err
	case "remove_tree":
		return "", os.RemoveAll(o.Path)
	case "exclude":
		return "", envfs.SetBlock(o.Path, o.Lines)
	case "save_version", "use_version", "claim_entry", "insert_entry", "remove_entry", "replace_entry", "adopt_entry", "adopt_block", "claim_block", "set_source",
		"claim_setting", "insert_setting", "remove_setting", "replace_setting", "adopt_setting":
		return "", nil
	case "copy_in":
		parent := filepath.Dir(o.Path)
		copy, err := os.MkdirTemp(parent, "."+filepath.Base(o.Path)+".appraisal-copy-")
		if err != nil {
			return "", err
		}
		if err := os.Remove(copy); err != nil {
			return "", err
		}
		defer os.RemoveAll(copy)
		if err := envfs.CopyTree(o.Link, copy); err != nil {
			return "", err
		}
		if err := os.Remove(o.Path); err != nil {
			return "", err
		}
		return "", os.Rename(copy, o.Path)
	}
	return "", fmt.Errorf("unknown op %q", o.Kind)
}

func checkUnchanged(o op) error {
	st, err := envfs.Stat(o.Path)
	if err != nil {
		return err
	}
	if st.Type == "link" {
		return fmt.Errorf("linked to %s: take over or unlink first", st.Link)
	}
	if o.SHA == "" && st.Type != "absent" || o.SHA != "" && (st.Type != "file" || st.SHA != o.SHA) {
		return errChangedSincePlan
	}
	return nil
}

func writeChecked(o op) error {
	if err := checkUnchanged(o); err != nil {
		return err
	}
	if o.Content == nil {
		return os.Remove(o.Path)
	}
	return envfs.WriteFile(o.Path, o.Content, o.Mode)
}

func clearPath(path string, links bool) error {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.IsDir() || (links && info.Mode()&os.ModeSymlink != 0) {
		return os.RemoveAll(path)
	}
	return nil
}
