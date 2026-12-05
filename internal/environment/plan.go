package environment

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"strings"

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
	"claim_memory": true, "claim_line": true, "adopt_memory": true, "adopt_line": true,
	"adopt_block": true, "claim_block": true,
}

const planChanged = "the plan changed since the dry run: review it again"

func planDigest(ops []op) string {
	h := sha256.New()
	field := func(h hash.Hash, s string) { fmt.Fprintf(h, "%d:%s", len(s), s) }
	for _, o := range ops {
		content := sha256.Sum256(o.Content)
		for _, s := range []string{o.Kind, o.Path, o.SHA, hex.EncodeToString(content[:]), fmt.Sprint(o.Content == nil, o.Mode), o.Link, strings.Join(o.Lines, "\n"), o.Detail} {
			field(h, s)
		}
	}
	return hex.EncodeToString(h.Sum(nil))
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
	res.Digest = planDigest(p.ops)
	if !req.DryRun && req.Expect != "" && req.Expect != res.Digest {
		res.Refused = planChanged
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
