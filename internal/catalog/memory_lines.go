package catalog

import (
	"database/sql"
	"errors"
)

type MemoryLine struct {
	PlacementID       int64
	Index, File, Line string
	After             string `json:",omitempty"`
	Created, Active   bool
}

const memoryLineColumns = `placement_id, idx, file, line, after, created, active`

func scanMemoryLines(rows *sql.Rows) ([]MemoryLine, error) {
	defer rows.Close()
	var out []MemoryLine
	for rows.Next() {
		var l MemoryLine
		if err := rows.Scan(&l.PlacementID, &l.Index, &l.File, &l.Line, &l.After, &l.Created, &l.Active); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (c *Catalog) MemoryLines(placementID int64) ([]MemoryLine, error) {
	rows, err := c.db.Query(`SELECT `+memoryLineColumns+` FROM catalog_memory_lines WHERE placement_id=? ORDER BY id`, placementID)
	if err != nil {
		return nil, err
	}
	return scanMemoryLines(rows)
}

func (c *Catalog) MemoryLineOwner(index, file string) (int64, error) {
	var id int64
	err := c.db.QueryRow(`SELECT placement_id FROM catalog_memory_lines WHERE idx=? AND file=? AND active=1`, index, file).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return id, err
}

func insertMemoryLine(tx *sql.Tx, l MemoryLine) error {
	_, err := tx.Exec(`INSERT INTO catalog_memory_lines(`+memoryLineColumns+`) VALUES(?,?,?,?,?,?,?)`,
		l.PlacementID, l.Index, l.File, l.Line, l.After, l.Created, l.Active)
	return err
}
