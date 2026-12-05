package environment

import (
	"bytes"
	"fmt"
	"slices"
	"strings"

	"appraisal/internal/api"
	"appraisal/internal/catalog"
	"appraisal/internal/envfs"
)

func (e *Env) ruleDrift(rows []catalog.RuleBlock) []api.DriftFile {
	out := []api.DriftFile{}
	for _, row := range rows {
		if !row.Active {
			continue
		}
		edit, err := e.openRuleEdit(row.Target)
		if err != nil {
			out = append(out, api.DriftFile{Path: row.Target, Status: "unreadable", Detail: err.Error()})
			continue
		}
		if !edit.exists {
			out = append(out, api.DriftFile{Path: row.Target, Status: "missing", Detail: row.Key})
			continue
		}
		doc, err := envfs.ParseBlocks(edit.after)
		if err != nil {
			out = append(out, api.DriftFile{Path: row.Target, Status: "unreadable", Detail: err.Error()})
			continue
		}
		block, found := doc.Find(row.Key)
		status := ""
		switch {
		case !found:
			status = "missing"
		case !bytes.Equal(edit.after[block.Start:block.End], []byte(row.Block)):
			status = "changed"
		}
		if status != "" {
			out = append(out, api.DriftFile{Path: row.Target, Status: status, Detail: fmt.Sprintf("%s in %s", row.Key, row.Target)})
		}
	}
	slices.SortFunc(out, func(a, b api.DriftFile) int {
		if c := strings.Compare(a.Path, b.Path); c != 0 {
			return c
		}
		return strings.Compare(a.Detail, b.Detail)
	})
	return out
}
