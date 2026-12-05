package environment

import (
	"errors"
	"fmt"
	"strings"

	"appraisal/internal/api"
	"appraisal/internal/backup"
	"appraisal/internal/catalog"
)

func (e *Env) Do(req api.ActionRequest) (api.ActionResult, error) {
	switch req.Action {
	case api.ActionMakeGlobal, api.ActionAddToProject:
		return e.Activate(req)
	case api.ActionDeactivate:
		return e.Deactivate(req)
	case api.ActionChooseVersion:
		return e.ChooseVersion(req)
	case api.ActionAdoptDrift:
		return e.AdoptDrift(req)
	case api.ActionRevertDrift:
		return e.RevertDrift(req)
	case api.ActionRestoreBackup:
		return e.Restore(req)
	case api.ActionTakeOver:
		return e.TakeOver(req)
	case api.ActionSetSource:
		return e.SetSource(req)
	case api.ActionFollowSource:
		return e.FollowSource(req)
	case api.ActionUpdateFromSource:
		return e.UpdateFromSource(req)
	case api.ActionExclude:
		return e.Exclude(req)
	case api.ActionUnexclude:
		return e.Unexclude(req)
	default:
		return api.ActionResult{}, badRequest("unknown action %q", req.Action)
	}
}

func (e *Env) Restore(req api.ActionRequest) (api.ActionResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if req.Run == "" {
		return api.ActionResult{}, badRequest("restore_backup needs Run")
	}
	preview, err := e.Backups.PlanRestore(req.Run)
	if errors.Is(err, catalog.ErrNotFound) {
		return api.ActionResult{}, badRequest("unknown backup run %q", req.Run)
	}
	if err != nil {
		return api.ActionResult{}, err
	}
	res := api.ActionResult{Action: api.ActionRestoreBackup, DryRun: req.DryRun, Changes: []api.Change{}, Warnings: []string{}, Backups: []string{}, Commands: []string{}}
	for _, path := range preview.Run.Paths {
		res.Changes = append(res.Changes, api.Change{Op: "restore", Path: path.Path, Detail: path.After.Type + " → " + path.Before.Type})
		res.Backups = append(res.Backups, path.Path)
	}
	if res.Refused = unrestorable(preview.Run); res.Refused != "" {
		return res, nil
	}
	if len(preview.Conflicts) > 0 {
		res.Refused = strings.Join(preview.Conflicts, ", ") + " changed after this backup"
		return res, nil
	}
	if req.DryRun {
		res.BackupDir, err = e.Backups.PlanDir(api.ActionRestoreBackup)
		return res, err
	}
	unlock, err := e.lockActions()
	if errors.Is(err, errActionRunning) {
		res.Refused = err.Error()
		return res, nil
	}
	if err != nil {
		return api.ActionResult{}, err
	}
	defer unlock()
	res.Run, err = e.Backups.Restore(req.Run)
	if err != nil {
		return api.ActionResult{}, err
	}
	info, err := e.Backups.Get(res.Run)
	if err != nil {
		return api.ActionResult{}, err
	}
	res.BackupDir = info.Dir
	return res, nil
}

func unrestorable(run backup.RunInfo) string {
	switch {
	case run.RestoredBy == "abort":
		return fmt.Sprintf("run %s was aborted: its changes were already put back", run.ID)
	case strings.HasPrefix(run.RestoredBy, "restoring:"):
		return fmt.Sprintf("run %s is being restored, or a restore of it stopped part-way", run.ID)
	case run.RestoredBy != "":
		return fmt.Sprintf("run %s was already restored by %s", run.ID, run.RestoredBy)
	case !run.Finished:
		return fmt.Sprintf("run %s did not finish; its backups are in %s", run.ID, run.Dir)
	}
	return ""
}

func (e *Env) BackupRuns() ([]api.BackupRun, error) {
	runs, err := e.Backups.List()
	if err != nil {
		return nil, err
	}
	out := make([]api.BackupRun, 0, len(runs))
	for _, run := range runs {
		out = append(out, backupRun(run))
	}
	return out, nil
}

func backupRun(run backup.RunInfo) api.BackupRun {
	out := api.BackupRun{Run: run.ID, Action: run.Action, Dir: run.Dir, RestoredBy: run.RestoredBy, CreatedAt: run.CreatedAt, Finished: run.Finished, Paths: []api.BackupPath{}}
	for _, path := range run.Paths {
		out.Paths = append(out.Paths, api.BackupPath{Path: path.Path, Before: path.Before.Type, After: path.After.Type})
	}
	return out
}
