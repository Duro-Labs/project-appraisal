package catalog

import (
	"database/sql"
	"errors"
	"time"
)

func (c *Catalog) SetItemSource(itemID int64, path string) error {
	if path == "" {
		_, err := c.db.Exec(`DELETE FROM catalog_item_sources WHERE item_id=?`, itemID)
		return err
	}
	_, err := c.db.Exec(`INSERT INTO catalog_item_sources(item_id, path, set_at) VALUES(?,?,?)
		ON CONFLICT(item_id) DO UPDATE SET path=excluded.path, set_at=excluded.set_at`, itemID, path, time.Now().Unix())
	return err
}

func (c *Catalog) ItemSource(itemID int64) (string, error) {
	var path string
	err := c.db.QueryRow(`SELECT path FROM catalog_item_sources WHERE item_id=?`, itemID).Scan(&path)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return path, err
}

func (c *Catalog) SourcedItems() (map[int64]bool, error) {
	rows, err := c.db.Query(`SELECT item_id FROM catalog_item_sources`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

func (c *Catalog) ProjectionRoots() ([]string, error) {
	rows, err := c.db.Query(`SELECT DISTINCT root FROM catalog_projections ORDER BY root`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var roots []string
	for rows.Next() {
		var root string
		if err := rows.Scan(&root); err != nil {
			return nil, err
		}
		roots = append(roots, root)
	}
	return roots, rows.Err()
}
