package catalog

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func putRule(t *testing.T, c *Catalog, name, body string) Ref {
	t.Helper()
	src, err := c.AddSource(Source{Kind: "scan", Label: "this machine"})
	if err != nil {
		t.Fatal(err)
	}
	ref, err := c.PutVersion(NewVersion{Key: "rule:" + name, Kind: "rule", Name: name, Tools: []string{"Claude", "Codex"},
		Files: []File{{Path: "x.md", Mode: 0o644, Content: []byte(body)}}, Origin: Origin{SourceID: src, Path: "/fixture/RULES.md"}})
	if err != nil {
		t.Fatal(err)
	}
	return ref
}

func TestRuleBlockOwnershipAndNilMeansUnchanged(t *testing.T) {
	c := openTest(t)
	a, b := putRule(t, c, "RULES.md#a", "# A\n"), putRule(t, c, "RULES.md#b", "# B\n")
	global, _ := c.GlobalWorkspace()
	row := RuleBlock{Tools: []string{"Codex"}, Target: "/fixture/AGENTS.md", Key: "rule:RULES.md#a", Block: "<!-- appraisal:item rule:RULES.md#a -->\n# A\n<!-- /appraisal:item -->\n", Created: "eol", Active: true}
	pa, err := c.SavePlacement(PlacementChange{Placement: Placement{ItemID: a.ItemID, WorkspaceID: global, State: "active", VersionID: a.VersionID}, Blocks: []RuleBlock{row}})
	if err != nil {
		t.Fatal(err)
	}
	got, err := c.RuleBlocks(pa)
	if err != nil || len(got) != 1 || got[0].PlacementID != pa || got[0].Block != row.Block || got[0].Created != "eol" || !got[0].Active || !slices.Equal(got[0].Tools, []string{"Codex"}) {
		t.Fatalf("rows %+v %v", got, err)
	}
	if owner, err := c.BlockOwner(row.Target, row.Key); err != nil || owner != pa {
		t.Fatalf("owner %d %v", owner, err)
	}
	other := row
	other.Block = "<!-- appraisal:item rule:RULES.md#a -->\nother\n<!-- /appraisal:item -->\n"
	if _, err := c.SavePlacement(PlacementChange{Placement: Placement{ItemID: b.ItemID, WorkspaceID: global, State: "active", VersionID: b.VersionID}, Blocks: []RuleBlock{other}}); err == nil {
		t.Fatal("two placements own one block key in one file")
	}
	p, _ := c.PlacementByID(pa)
	p.Pinned = true
	if _, err := c.SavePlacement(PlacementChange{Placement: p}); err != nil {
		t.Fatal(err)
	}
	if got, _ := c.RuleBlocks(pa); len(got) != 1 {
		t.Fatalf("nil Blocks dropped rows: %+v", got)
	}
	inactive := row
	inactive.Active = false
	if _, err := c.SavePlacement(PlacementChange{Placement: p, Blocks: []RuleBlock{inactive}}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.BlockOwner(row.Target, row.Key); err != ErrNotFound {
		t.Fatalf("inactive row still owns: %v", err)
	}
	if _, err := c.SavePlacement(PlacementChange{Placement: p, Blocks: []RuleBlock{}}); err != nil {
		t.Fatal(err)
	}
	if got, _ := c.RuleBlocks(pa); len(got) != 0 {
		t.Fatalf("empty Blocks kept rows: %+v", got)
	}
}

func TestSnapshotCarriesBlocksOnlyWhenPresent(t *testing.T) {
	c := openTest(t)
	skill := putSkill(t, c, "release-notes", "# v1\n")
	rule := putRule(t, c, "RULES.md#a", "# A\n")
	global, _ := c.GlobalWorkspace()
	if _, err := c.SavePlacement(PlacementChange{Placement: Placement{ItemID: skill.ItemID, WorkspaceID: global, State: "active", VersionID: skill.VersionID}}); err != nil {
		t.Fatal(err)
	}
	snap, _ := c.SnapshotPlacements([]PlacementKey{{ItemID: skill.ItemID, WorkspaceID: global}}, nil)
	if body, _ := json.Marshal(snap); strings.Contains(string(body), "Blocks") {
		t.Fatalf("skill snapshot mentions Blocks: %s", body)
	}
	row := RuleBlock{Tools: []string{"Claude"}, Target: "/fixture/CLAUDE.md", Key: "rule:RULES.md#a", Block: "b", Created: "file", Active: true}
	if _, err := c.SavePlacement(PlacementChange{Placement: Placement{ItemID: rule.ItemID, WorkspaceID: global, State: "active", VersionID: rule.VersionID}, Blocks: []RuleBlock{row}}); err != nil {
		t.Fatal(err)
	}
	keys := []PlacementKey{{ItemID: rule.ItemID, WorkspaceID: global}}
	before, _ := c.SnapshotPlacements(keys, nil)
	if len(before.Blocks) != 1 || before.Blocks[0].Created != "file" {
		t.Fatalf("rule snapshot %+v", before.Blocks)
	}
	if _, err := c.SavePlacement(PlacementChange{Placement: before.Placements[0], Blocks: []RuleBlock{}}); err != nil {
		t.Fatal(err)
	}
	if err := c.RestoreSnapshot(before); err != nil {
		t.Fatal(err)
	}
	if got, _ := c.RuleBlocks(before.Placements[0].ID); len(got) != 1 || got[0].Block != row.Block {
		t.Fatalf("restored rows %+v", got)
	}
	if err := c.RestoreSnapshot(Snapshot{Keys: keys}); err != nil {
		t.Fatalf("restore removing a placement with blocks: %v", err)
	}
}
