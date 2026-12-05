package environment

import (
	"appraisal/internal/api"
	"appraisal/internal/catalog"
)

type op struct {
	Kind    string
	Path    string
	Content []byte
	Mode    uint32
	Link    string
	Lines   []string
	Detail  string
	SHA     string
}

type plan struct {
	action     string
	ops        []op
	warnings   []string
	refused    string
	keys       []catalog.PlacementKey
	workspaces []int64
	sourceIDs  []int64
	stops      []string
	commands   []string
	commit     func() error
	placement  *catalog.PlacementChange
	files      []catalog.File

	overwriteDrift bool
}

var catalogOnly = map[string]bool{
	"save_version": true, "use_version": true, "claim_entry": true, "insert_entry": true,
	"remove_entry": true, "replace_entry": true, "adopt_entry": true, "set_source": true,
	"claim_setting": true, "insert_setting": true, "remove_setting": true, "replace_setting": true, "adopt_setting": true,
}

func (e *Env) finish(p *plan, req api.ActionRequest) (api.ActionResult, error) {
	res := api.ActionResult{
		Action:   p.action,
		DryRun:   req.DryRun,
		Changes:  []api.Change{},
		Warnings: append([]string{}, p.warnings...),
		Backups:  []string{},
		Commands: append([]string{}, p.commands...),
	}
	if p.refused != "" {
		res.Refused = p.refused
		return res, nil
	}
	seen := map[string]bool{}
	for _, o := range p.ops {
		res.Changes = append(res.Changes, api.Change{Op: o.Kind, Path: o.Path, Detail: o.Detail})
		if !catalogOnly[o.Kind] && !seen[o.Path] {
			seen[o.Path] = true
			res.Backups = append(res.Backups, o.Path)
		}
	}
	if req.DryRun {
		dir, err := e.Backups.PlanDir(p.action)
		if err != nil {
			return api.ActionResult{}, err
		}
		res.BackupDir = dir
		return res, nil
	}
	return e.apply(p, req, res)
}
