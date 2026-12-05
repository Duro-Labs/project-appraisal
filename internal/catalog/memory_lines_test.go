package catalog

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func putMemory(t *testing.T, c *Catalog, name string) Ref {
	t.Helper()
	src, err := c.AddSource(Source{Kind: "scan", Label: "this machine"})
	if err != nil {
		t.Fatal(err)
	}
	ref, err := c.PutVersion(NewVersion{Key: "repo:github.com/example-org/example-app:.claude/memory/" + name, Kind: "memory", Name: name, Tools: []string{"Claude"},
		Files: []File{{Path: name, Mode: 0o644, Content: []byte("---\nname: " + name + "\n---\nInvented fact.\n")}}, Origin: Origin{SourceID: src, Path: "/fixture/memory/" + name}})
	if err != nil {
		t.Fatal(err)
	}
	return ref
}

func memoryProject(t *testing.T, c *Catalog) int64 {
	t.Helper()
	id, err := c.PutWorkspace(Workspace{Path: "/fixture/example-app", Remote: "github.com/example-org/example-app", Name: "example-app"})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestMigrationSevenCreatesMemoryLinesOnly(t *testing.T) {
	c := openTest(t)
	rows, err := c.db.Query(`SELECT name FROM pragma_table_info('catalog_memory_lines') ORDER BY cid`)
	if err != nil {
		t.Fatal(err)
	}
	var cols []string
	for rows.Next() {
		var name string
		rows.Scan(&name)
		cols = append(cols, name)
	}
	rows.Close()
	if got := strings.Join(cols, ","); got != "id,placement_id,idx,file,line,after,created,active" {
		t.Fatalf("columns %s", got)
	}
	var n int
	if err := c.db.QueryRow(`SELECT COUNT(*) FROM catalog_migrations WHERE version=7`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("migration 7 recorded %d %v", n, err)
	}
	if err := migrate(c.db); err != nil {
		t.Fatalf("second migrate: %v", err)
	}
}

func TestMemoryLineHasOneActiveOwner(t *testing.T) {
	c := openTest(t)
	a, b := putMemory(t, c, "a.md"), putMemory(t, c, "b.md")
	ws := memoryProject(t, c)
	row := MemoryLine{Index: "/fixture/memory/MEMORY.md", File: "a.md", Line: "- [A](a.md)", Active: true}
	pa, err := c.SavePlacement(PlacementChange{Placement: Placement{ItemID: a.ItemID, WorkspaceID: ws, State: "active", VersionID: a.VersionID}, MemoryLines: []MemoryLine{row}})
	if err != nil {
		t.Fatal(err)
	}
	if owner, err := c.MemoryLineOwner(row.Index, row.File); err != nil || owner != pa {
		t.Fatalf("owner %d %v", owner, err)
	}
	if _, err := c.SavePlacement(PlacementChange{Placement: Placement{ItemID: b.ItemID, WorkspaceID: ws, State: "active", VersionID: b.VersionID}, MemoryLines: []MemoryLine{row}}); err == nil {
		t.Fatal("two placements own one index line")
	}
	row.Active = false
	if _, err := c.SavePlacement(PlacementChange{Placement: Placement{ItemID: b.ItemID, WorkspaceID: ws, State: "inactive", VersionID: b.VersionID}, MemoryLines: []MemoryLine{row}}); err != nil {
		t.Fatalf("inactive row: %v", err)
	}
	if _, err := c.MemoryLineOwner(row.Index, "b.md"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("owner of an unowned line: %v", err)
	}
}

func TestSavePlacementReplacesMemoryLinesOnlyWhenGiven(t *testing.T) {
	c := openTest(t)
	a := putMemory(t, c, "a.md")
	ws := memoryProject(t, c)
	p := Placement{ItemID: a.ItemID, WorkspaceID: ws, State: "active", VersionID: a.VersionID}
	id, err := c.SavePlacement(PlacementChange{Placement: p, MemoryLines: []MemoryLine{{Index: "/fixture/memory/MEMORY.md", File: "a.md", Line: "- [A](a.md)", Active: true}}})
	if err != nil {
		t.Fatal(err)
	}
	p.ID = id
	if _, err := c.SavePlacement(PlacementChange{Placement: p}); err != nil {
		t.Fatal(err)
	}
	if got, _ := c.MemoryLines(id); len(got) != 1 {
		t.Fatalf("nil MemoryLines dropped rows: %+v", got)
	}
	if _, err := c.SavePlacement(PlacementChange{Placement: p, MemoryLines: []MemoryLine{}}); err != nil {
		t.Fatal(err)
	}
	if got, _ := c.MemoryLines(id); len(got) != 0 {
		t.Fatalf("empty MemoryLines kept rows: %+v", got)
	}
}

func TestSnapshotRestoresMemoryLines(t *testing.T) {
	c := openTest(t)
	a := putMemory(t, c, "a.md")
	ws := memoryProject(t, c)
	row := MemoryLine{Index: "/fixture/memory/MEMORY.md", File: "a.md", Line: "- [A](a.md) — invented", After: "# Index", Created: true, Active: true}
	id, err := c.SavePlacement(PlacementChange{Placement: Placement{ItemID: a.ItemID, WorkspaceID: ws, State: "active", VersionID: a.VersionID}, MemoryLines: []MemoryLine{row}})
	if err != nil {
		t.Fatal(err)
	}
	keys := []PlacementKey{{ItemID: a.ItemID, WorkspaceID: ws}}
	before, err := c.SnapshotPlacements(keys, nil)
	if err != nil {
		t.Fatal(err)
	}
	changed := row
	changed.Line, changed.Active = "- [A](a.md) — reworded", false
	if _, err := c.SavePlacement(PlacementChange{Placement: before.Placements[0], MemoryLines: []MemoryLine{changed}}); err != nil {
		t.Fatal(err)
	}
	if err := c.RestoreSnapshot(before); err != nil {
		t.Fatal(err)
	}
	got, _ := c.MemoryLines(id)
	row.PlacementID = id
	if len(got) != 1 || got[0] != row {
		t.Fatalf("restored %+v, want %+v", got, row)
	}
	if err := c.RestoreSnapshot(Snapshot{Keys: keys}); err != nil {
		t.Fatalf("restore removing a placement with memory lines: %v", err)
	}
}

func TestSkillRunsStoreNoMemoryLinesKey(t *testing.T) {
	c := openTest(t)
	skill := putSkill(t, c, "release-notes", "# v1\n")
	global, _ := c.GlobalWorkspace()
	if _, err := c.SavePlacement(PlacementChange{Placement: Placement{ItemID: skill.ItemID, WorkspaceID: global, State: "active", VersionID: skill.VersionID}}); err != nil {
		t.Fatal(err)
	}
	keys := []PlacementKey{{ItemID: skill.ItemID, WorkspaceID: global}}
	snap, _ := c.SnapshotPlacements(keys, nil)
	body, _ := json.Marshal(snap)
	if strings.Contains(string(body), "MemoryLines") {
		t.Fatalf("skill snapshot mentions MemoryLines: %s", body)
	}
	var older Snapshot
	if err := json.Unmarshal(body, &older); err != nil {
		t.Fatal(err)
	}
	if err := c.RestoreSnapshot(older); err != nil {
		t.Fatalf("restore of a snapshot without MemoryLines: %v", err)
	}
	if p, err := c.Placement(skill.ItemID, global); err != nil || p.State != "active" {
		t.Fatalf("placement after restore %+v %v", p, err)
	}
}
