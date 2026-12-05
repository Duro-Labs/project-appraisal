package catalog

import (
	"database/sql"
	"errors"
)

type RuleBlock struct {
	PlacementID                 int64
	Tools                       []string
	Target, Key, Block, Created string
	Active                      bool
}

const ruleBlockColumns = `placement_id, tools, target, key, block, created, active`

func scanRuleBlocks(rows *sql.Rows) ([]RuleBlock, error) {
	defer rows.Close()
	var out []RuleBlock
	for rows.Next() {
		var b RuleBlock
		var tools string
		if err := rows.Scan(&b.PlacementID, &tools, &b.Target, &b.Key, &b.Block, &b.Created, &b.Active); err != nil {
			return nil, err
		}
		var err error
		if b.Tools, err = decodeTools(tools); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (c *Catalog) RuleBlocks(placementID int64) ([]RuleBlock, error) {
	rows, err := c.db.Query(`SELECT `+ruleBlockColumns+` FROM catalog_rule_blocks WHERE placement_id=? ORDER BY id`, placementID)
	if err != nil {
		return nil, err
	}
	return scanRuleBlocks(rows)
}

func (c *Catalog) RuleBlocksAt(target string) ([]RuleBlock, error) {
	rows, err := c.db.Query(`SELECT `+ruleBlockColumns+` FROM catalog_rule_blocks WHERE target=? ORDER BY id`, target)
	if err != nil {
		return nil, err
	}
	return scanRuleBlocks(rows)
}

func (c *Catalog) BlockOwner(target, key string) (int64, error) {
	var id int64
	err := c.db.QueryRow(`SELECT placement_id FROM catalog_rule_blocks WHERE target=? AND key=? AND active=1`, target, key).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return id, err
}

func insertRuleBlock(tx *sql.Tx, b RuleBlock) error {
	tools, err := encodeTools(b.Tools)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO catalog_rule_blocks(placement_id, tools, target, key, block, created, active) VALUES(?,?,?,?,?,?,?)`,
		b.PlacementID, tools, b.Target, b.Key, b.Block, b.Created, b.Active)
	return err
}

func (c *Catalog) ItemByKey(key string) (ItemInfo, error) {
	var id int64
	err := c.db.QueryRow(`SELECT id FROM catalog_items WHERE key=?`, key).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return ItemInfo{}, ErrNotFound
	}
	if err != nil {
		return ItemInfo{}, err
	}
	return c.ItemInfo(id)
}
