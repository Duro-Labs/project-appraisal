package catalog

import (
	"encoding/json"
	"strings"
	"testing"
)

func putHook(t *testing.T, c *Catalog, name string) Ref {
	t.Helper()
	src, err := c.AddSource(Source{Kind: "scan", Label: "this machine"})
	if err != nil {
		t.Fatal(err)
	}
	ref, err := c.PutVersion(NewVersion{Key: "hook:" + name, Kind: "hook", Name: name, Tools: []string{"Claude"},
		Files: []File{{Path: name, Mode: 0o755, Content: []byte("#!/bin/sh\n")}}, Origin: Origin{SourceID: src, Path: "/fixture/" + name}})
	if err != nil {
		t.Fatal(err)
	}
	return ref
}

func TestConfigEntriesOwnershipAndNilMeansUnchanged(t *testing.T) {
	c := openTest(t)
	a, b := putHook(t, c, "a.sh"), putHook(t, c, "b.sh")
	global, _ := c.GlobalWorkspace()
	row := ConfigEntry{Tool: "Claude", Config: "/fixture/settings.json", Event: "PreToolUse", Matcher: "Bash", Entry: `{"command":"/fixture/a.sh"}`, Active: true}
	pa, err := c.SavePlacement(PlacementChange{Placement: Placement{ItemID: a.ItemID, WorkspaceID: global, State: "active", VersionID: a.VersionID}, Entries: []ConfigEntry{row}})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := c.ConfigEntries(pa); len(got) != 1 || got[0].PlacementID != pa || got[0].Entry != row.Entry || !got[0].Active {
		t.Fatalf("rows %+v", got)
	}
	if owner, err := c.EntryOwner(row.Config, row.Event, row.Matcher, row.Entry); err != nil || owner != pa {
		t.Fatalf("owner %d %v", owner, err)
	}
	if _, err := c.SavePlacement(PlacementChange{Placement: Placement{ItemID: b.ItemID, WorkspaceID: global, State: "active", VersionID: b.VersionID}, Entries: []ConfigEntry{row}}); err == nil {
		t.Fatal("two placements own one entry")
	}
	p, _ := c.PlacementByID(pa)
	p.Pinned = true
	if _, err := c.SavePlacement(PlacementChange{Placement: p}); err != nil {
		t.Fatal(err)
	}
	if got, _ := c.ConfigEntries(pa); len(got) != 1 {
		t.Fatalf("nil Entries dropped rows: %+v", got)
	}
	inactive := row
	inactive.Active = false
	if _, err := c.SavePlacement(PlacementChange{Placement: p, Entries: []ConfigEntry{inactive}}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.EntryOwner(row.Config, row.Event, row.Matcher, row.Entry); err != ErrNotFound {
		t.Fatalf("inactive row still owns: %v", err)
	}
	if _, err := c.SavePlacement(PlacementChange{Placement: p, Entries: []ConfigEntry{}}); err != nil {
		t.Fatal(err)
	}
	if got, _ := c.ConfigEntries(pa); len(got) != 0 {
		t.Fatalf("empty Entries kept rows: %+v", got)
	}
}

func TestSnapshotCarriesEntriesOnlyWhenPresent(t *testing.T) {
	c := openTest(t)
	skill := putSkill(t, c, "release-notes", "# v1\n")
	hook := putHook(t, c, "a.sh")
	global, _ := c.GlobalWorkspace()
	if _, err := c.SavePlacement(PlacementChange{Placement: Placement{ItemID: skill.ItemID, WorkspaceID: global, State: "active", VersionID: skill.VersionID}}); err != nil {
		t.Fatal(err)
	}
	snap, _ := c.SnapshotPlacements([]PlacementKey{{ItemID: skill.ItemID, WorkspaceID: global}}, nil)
	if body, _ := json.Marshal(snap); strings.Contains(string(body), "Entries") {
		t.Fatalf("skill snapshot mentions Entries: %s", body)
	}
	row := ConfigEntry{Tool: "Claude", Config: "/fixture/settings.json", Event: "Stop", Entry: `{"command":"/fixture/a.sh"}`, Created: "event", Active: true}
	if _, err := c.SavePlacement(PlacementChange{Placement: Placement{ItemID: hook.ItemID, WorkspaceID: global, State: "active", VersionID: hook.VersionID}, Entries: []ConfigEntry{row}}); err != nil {
		t.Fatal(err)
	}
	keys := []PlacementKey{{ItemID: hook.ItemID, WorkspaceID: global}}
	before, _ := c.SnapshotPlacements(keys, nil)
	if len(before.Entries) != 1 || before.Entries[0].Created != "event" {
		t.Fatalf("hook snapshot %+v", before.Entries)
	}
	if _, err := c.SavePlacement(PlacementChange{Placement: before.Placements[0], Entries: []ConfigEntry{}}); err != nil {
		t.Fatal(err)
	}
	if err := c.RestoreSnapshot(before); err != nil {
		t.Fatal(err)
	}
	if got, _ := c.ConfigEntries(before.Placements[0].ID); len(got) != 1 || got[0].Entry != row.Entry {
		t.Fatalf("restored rows %+v", got)
	}
	if err := c.RestoreSnapshot(Snapshot{Keys: keys}); err != nil {
		t.Fatalf("restore removing a placement with entries: %v", err)
	}
}

func TestHookBindingQueriesUseOnlyScanSources(t *testing.T) {
	c := openTest(t)
	ref := putHook(t, c, "a.sh")
	scan, err := c.AddSource(Source{Kind: "scan", Label: "fixture scan"})
	if err != nil {
		t.Fatal(err)
	}
	branch, err := c.AddSource(Source{Kind: "branch", Label: "fixture branch"})
	if err != nil {
		t.Fatal(err)
	}
	want := HookBinding{ItemID: ref.ItemID, Tool: "Claude", Workspace: "global", Config: "/fixture/settings.json", Event: "Stop", Entry: `{"command":"/fixture/a.sh"}`}
	other := want
	other.Entry = `{"command":"/fixture/branch.sh"}`
	if err := c.ReplaceHookBindings(scan, []HookBinding{want}); err != nil {
		t.Fatal(err)
	}
	if err := c.ReplaceHookBindings(branch, []HookBinding{other}); err != nil {
		t.Fatal(err)
	}
	bindings, err := c.HookBindingsFor(ref.ItemID, "Claude", "global")
	if err != nil || len(bindings) != 1 || bindings[0] != want {
		t.Fatalf("scan bindings %+v %v", bindings, err)
	}
	if id, err := c.HookBindingItem(want.Tool, want.Config, want.Event, want.Matcher, want.Entry); err != nil || id != ref.ItemID {
		t.Fatalf("binding item %d %v", id, err)
	}
	if _, err := c.HookBindingItem(other.Tool, other.Config, other.Event, other.Matcher, other.Entry); err != ErrNotFound {
		t.Fatalf("branch binding found: %v", err)
	}
}
