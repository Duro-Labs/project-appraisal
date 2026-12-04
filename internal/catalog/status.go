package catalog

import (
	"encoding/json"
	"time"
)

type SourceStatus struct {
	Kind, Label string
	UpdatedAt   time.Time
	Counts      map[string]int
}

type Status struct {
	Sources     []SourceStatus
	States      map[string]int
	Reasons     map[string]int
	Unaccounted int
}

func (c *Catalog) Status() (Status, error) {
	out := Status{Sources: []SourceStatus{}, States: map[string]int{}, Reasons: map[string]int{}}
	rows, err := c.db.Query(`SELECT kind, label, updated_at, counts FROM catalog_sources ORDER BY kind, label`)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var source SourceStatus
		var updated int64
		var counts string
		if err := rows.Scan(&source.Kind, &source.Label, &updated, &counts); err != nil {
			rows.Close()
			return out, err
		}
		source.UpdatedAt = time.Unix(updated, 0)
		if err := json.Unmarshal([]byte(counts), &source.Counts); err != nil {
			rows.Close()
			return out, err
		}
		if source.Counts == nil {
			source.Counts = map[string]int{}
		}
		out.Sources = append(out.Sources, source)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return out, err
	}
	rows.Close()
	rows, err = c.db.Query(`SELECT CASE WHEN f.version_id IS NOT NULL THEN 'unmanaged' WHEN f.builtin != '' THEN 'builtin' WHEN f.reason != '' THEN 'not_ingested' ELSE 'unaccounted' END, f.reason, COUNT(*)
		FROM catalog_findings f JOIN catalog_sources s ON s.id=f.source_id AND s.kind='scan' GROUP BY 1, 2`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var state, reason string
		var count int
		if err := rows.Scan(&state, &reason, &count); err != nil {
			return out, err
		}
		out.States[state] += count
		if state == "not_ingested" {
			out.Reasons[reason] += count
		}
		if state == "unaccounted" {
			out.Unaccounted += count
		}
	}
	return out, rows.Err()
}
