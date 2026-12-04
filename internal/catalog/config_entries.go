package catalog

import (
	"database/sql"
	"errors"
	"fmt"
)

type ConfigEntry struct {
	PlacementID                                  int64
	Tool, Config, Event, Matcher, Entry, Created string
	Active                                       bool
}

const configEntryColumns = `placement_id, tool, config, event, matcher, entry, created, active`

func scanConfigEntries(rows *sql.Rows) ([]ConfigEntry, error) {
	defer rows.Close()
	var entries []ConfigEntry
	for rows.Next() {
		var e ConfigEntry
		if err := rows.Scan(&e.PlacementID, &e.Tool, &e.Config, &e.Event, &e.Matcher, &e.Entry, &e.Created, &e.Active); err != nil {
			return nil, err
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}

func (c *Catalog) ConfigEntries(placementID int64) ([]ConfigEntry, error) {
	rows, err := c.db.Query(`SELECT `+configEntryColumns+` FROM catalog_config_entries WHERE placement_id=? ORDER BY id`, placementID)
	if err != nil {
		return nil, err
	}
	return scanConfigEntries(rows)
}

func (c *Catalog) EntryOwner(config, event, matcher, entry string) (int64, error) {
	var id int64
	err := c.db.QueryRow(`SELECT placement_id FROM catalog_config_entries WHERE config=? AND event=? AND matcher=? AND entry=? AND active=1`, config, event, matcher, entry).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return id, err
}

func (c *Catalog) HookBindingsFor(itemID int64, tool, workspace string) ([]HookBinding, error) {
	rows, err := c.db.Query(`SELECT DISTINCT b.item_id, b.tool, b.workspace, b.config, b.event, b.matcher, b.entry
		FROM catalog_hook_bindings b JOIN catalog_sources s ON s.id=b.source_id AND s.kind='scan'
		WHERE b.item_id=? AND b.tool=? AND b.workspace=? ORDER BY b.config, b.event, b.matcher, b.entry`, itemID, tool, workspace)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HookBinding{}
	for rows.Next() {
		var b HookBinding
		if err := rows.Scan(&b.ItemID, &b.Tool, &b.Workspace, &b.Config, &b.Event, &b.Matcher, &b.Entry); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (c *Catalog) HookBindingItem(tool, config, event, matcher, entry string) (int64, error) {
	rows, err := c.db.Query(`SELECT DISTINCT b.item_id FROM catalog_hook_bindings b JOIN catalog_sources s ON s.id=b.source_id AND s.kind='scan'
		WHERE b.tool=? AND b.config=? AND b.event=? AND b.matcher=? AND b.entry=?`, tool, config, event, matcher, entry)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var id int64
	count := 0
	for rows.Next() {
		if err := rows.Scan(&id); err != nil {
			return 0, err
		}
		count++
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if count == 0 {
		return 0, ErrNotFound
	}
	if count > 1 {
		return 0, fmt.Errorf("%s %s: entry is bound to several items", config, event)
	}
	return id, nil
}

func insertConfigEntry(tx *sql.Tx, e ConfigEntry) error {
	_, err := tx.Exec(`INSERT INTO catalog_config_entries(placement_id, tool, config, event, matcher, entry, created, active) VALUES(?,?,?,?,?,?,?,?)`,
		e.PlacementID, e.Tool, e.Config, e.Event, e.Matcher, e.Entry, e.Created, e.Active)
	return err
}
