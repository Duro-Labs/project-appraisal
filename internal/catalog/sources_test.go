package catalog

import (
	"path/filepath"
	"testing"

	"appraisal/internal/store"
)

func openTest(t *testing.T) *Catalog {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "appraisal.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	c, err := Open(st.DB())
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func putSkill(t *testing.T, c *Catalog, name, body string) Ref {
	t.Helper()
	src, err := c.AddSource(Source{Kind: "scan", Label: "this machine"})
	if err != nil {
		t.Fatal(err)
	}
	ref, err := c.PutVersion(NewVersion{Key: "skill:" + name, Kind: "skill", Name: name, Tools: []string{"Claude"},
		Files: []File{{Path: "SKILL.md", Mode: 0o644, Content: []byte(body)}}, Origin: Origin{SourceID: src, Path: "/fixture/" + name}})
	if err != nil {
		t.Fatal(err)
	}
	return ref
}

func TestItemSourceRoundTrip(t *testing.T) {
	c := openTest(t)
	ref := putSkill(t, c, "release-notes", "# v1\n")
	if got, err := c.ItemSource(ref.ItemID); err != nil || got != "" {
		t.Fatalf("unset source = %q, %v", got, err)
	}
	if err := c.SetItemSource(ref.ItemID, "/fixture/edit/release-notes"); err != nil {
		t.Fatal(err)
	}
	if got, _ := c.ItemSource(ref.ItemID); got != "/fixture/edit/release-notes" {
		t.Fatalf("source = %q", got)
	}
	if err := c.SetItemSource(ref.ItemID, "/fixture/elsewhere"); err != nil {
		t.Fatal(err)
	}
	if got, _ := c.ItemSource(ref.ItemID); got != "/fixture/elsewhere" {
		t.Fatalf("replaced source = %q", got)
	}
	if err := c.SetItemSource(ref.ItemID, ""); err != nil {
		t.Fatal(err)
	}
	if got, _ := c.ItemSource(ref.ItemID); got != "" {
		t.Fatalf("cleared source = %q", got)
	}
}

func TestPlacementFollowDefaultsOnAndRoundTrips(t *testing.T) {
	c := openTest(t)
	ref := putSkill(t, c, "release-notes", "# v1\n")
	global, err := c.GlobalWorkspace()
	if err != nil {
		t.Fatal(err)
	}
	id, err := c.SavePlacement(PlacementChange{Placement: Placement{ItemID: ref.ItemID, WorkspaceID: global, State: "inactive", VersionID: ref.VersionID, Follow: true}})
	if err != nil {
		t.Fatal(err)
	}
	p, err := c.PlacementByID(id)
	if err != nil || !p.Follow {
		t.Fatalf("follow not saved: %+v %v", p, err)
	}
	snap, err := c.SnapshotPlacements([]PlacementKey{{ItemID: ref.ItemID, WorkspaceID: global}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	p.Follow = false
	if _, err := c.SavePlacement(PlacementChange{Placement: p}); err != nil {
		t.Fatal(err)
	}
	if err := c.RestoreSnapshot(snap); err != nil {
		t.Fatal(err)
	}
	if p, _ := c.PlacementByID(id); !p.Follow {
		t.Fatal("restore lost follow")
	}
	app, err := c.PutWorkspace(Workspace{Path: "/fixture/app", Name: "app"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.DB().Exec(`INSERT INTO catalog_placements(item_id, workspace_id, state, version_id, updated_at) VALUES(?,?,?,?,0)`, ref.ItemID, app, "inactive", ref.VersionID); err != nil {
		t.Fatal(err)
	}
	var follow int
	if err := c.DB().QueryRow(`SELECT follow FROM catalog_placements WHERE workspace_id=?`, app).Scan(&follow); err != nil || follow != 1 {
		t.Fatalf("column default follow=%d %v", follow, err)
	}
}
