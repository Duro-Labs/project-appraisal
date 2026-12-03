package catalog

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"
)

func placed(t *testing.T) (*Catalog, Ref, int64, int64) {
	t.Helper()
	c := open(t)
	src, _ := c.AddSource(Source{Kind: "scan", Label: "this machine"})
	ref, err := c.PutVersion(NewVersion{Key: "skill:release-notes", Kind: "skill", Name: "release-notes", Tools: []string{"Claude", "Codex", "Cursor"},
		Files:  []File{{Path: "SKILL.md", Mode: 0o644, Content: []byte("# Release notes\n")}, {Path: "REFERENCE.md", Mode: 0o644, Content: []byte("ref\n"), Link: "../shared/REFERENCE.md"}},
		Origin: Origin{SourceID: src, Path: "/h/.claude/skills/release-notes/SKILL.md"}})
	if err != nil {
		t.Fatal(err)
	}
	global, err := c.GlobalWorkspace()
	if err != nil {
		t.Fatal(err)
	}
	project, err := c.PutWorkspace(Workspace{Path: "/work/example-app", Remote: "github.com/example-org/example-app", Name: "example-app"})
	if err != nil {
		t.Fatal(err)
	}
	return c, ref, global, project
}

func TestSavePlacementReplacesProjectionsAndExcludes(t *testing.T) {
	c, ref, _, project := placed(t)
	id, err := c.SavePlacement(PlacementChange{
		Placement:   Placement{ItemID: ref.ItemID, WorkspaceID: project, State: "active", VersionID: ref.VersionID, Tools: []string{"Claude", "Cursor"}},
		Projections: []Projection{{Path: "/work/example-app/.claude/skills/release-notes/SKILL.md", Root: "/work/example-app/.claude/skills/release-notes", Location: "p-claude", Type: "file", SHA: "abc", Mode: 0o644}},
		Excludes:    []Exclude{{GitCommon: "/work/example-app/.git", Pattern: "/.claude/skills/release-notes/"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	p, err := c.Placement(ref.ItemID, project)
	if err != nil || p.ID != id || p.State != "active" || !slices.Equal(p.Tools, []string{"Claude", "Cursor"}) {
		t.Fatalf("placement %+v, %v", p, err)
	}
	if rows, _ := c.Projections(id); len(rows) != 1 || rows[0].Mode != 0o644 {
		t.Fatalf("projections %+v", rows)
	}
	if got, _ := c.ProjectionAt("/work/example-app/.claude/skills/release-notes/SKILL.md"); got.PlacementID != id {
		t.Fatalf("projection at path: %+v", got)
	}
	if patterns, _ := c.ExcludePatterns("/work/example-app/.git"); !slices.Equal(patterns, []string{"/.claude/skills/release-notes/"}) {
		t.Fatalf("patterns %v", patterns)
	}
	if own, _ := c.Excludes(id); len(own) != 1 || own[0].Pattern != "/.claude/skills/release-notes/" {
		t.Fatalf("excludes of placement %+v", own)
	}
	again, err := c.SavePlacement(PlacementChange{Placement: Placement{ID: id, ItemID: ref.ItemID, WorkspaceID: project, State: "inactive", VersionID: ref.VersionID, Tools: p.Tools}})
	if err != nil || again != id {
		t.Fatalf("deactivate: %d, %v", again, err)
	}
	if rows, _ := c.Projections(id); len(rows) != 0 {
		t.Fatalf("projections left: %+v", rows)
	}
	if patterns, _ := c.ExcludePatterns("/work/example-app/.git"); patterns == nil || len(patterns) != 0 {
		t.Fatalf("patterns left: %#v", patterns)
	}
	if _, err := c.Placement(ref.ItemID, 9999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing placement: %v", err)
	}
}

func TestPlacementStateIsChecked(t *testing.T) {
	c, ref, global, _ := placed(t)
	if _, err := c.SavePlacement(PlacementChange{Placement: Placement{ItemID: ref.ItemID, WorkspaceID: global, State: "on", VersionID: ref.VersionID}}); err == nil {
		t.Fatal("state 'on' accepted")
	}
}

func TestSnapshotRestoresPlacementRows(t *testing.T) {
	c, ref, global, project := placed(t)
	id, err := c.SavePlacement(PlacementChange{Placement: Placement{ItemID: ref.ItemID, WorkspaceID: global, State: "active", VersionID: ref.VersionID, Tools: []string{"Claude"}},
		Projections: []Projection{{Path: "/h/.claude/skills/release-notes/SKILL.md", Root: "/h/.claude/skills/release-notes", Location: "claude", Type: "file", SHA: "abc", Mode: 0o644}}})
	if err != nil {
		t.Fatal(err)
	}
	keys := []PlacementKey{{ref.ItemID, global}, {ref.ItemID, project}}
	snap, err := c.SnapshotPlacements(keys, []int64{project})
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(snap)
	var decoded Snapshot
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SavePlacement(PlacementChange{Placement: Placement{ID: id, ItemID: ref.ItemID, WorkspaceID: global, State: "inactive", VersionID: ref.VersionID, Tools: []string{"Claude"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SavePlacement(PlacementChange{Placement: Placement{ItemID: ref.ItemID, WorkspaceID: project, State: "active", VersionID: ref.VersionID}}); err != nil {
		t.Fatal(err)
	}
	if err := c.SetTakeover(Takeover{WorkspaceID: project, Kind: "skill", At: 1}); err != nil {
		t.Fatal(err)
	}
	if p, err := c.Placement(ref.ItemID, project); err != nil || p.State != "active" {
		t.Fatalf("project placement before restore: %+v, %v", p, err)
	}
	if takeovers, _ := c.Takeovers(project); len(takeovers) != 1 {
		t.Fatalf("takeover before restore: %+v", takeovers)
	}
	if err := c.RestoreSnapshot(decoded); err != nil {
		t.Fatal(err)
	}
	if p, _ := c.Placement(ref.ItemID, global); p.ID != id || p.State != "active" {
		t.Fatalf("global placement %+v", p)
	}
	if rows, _ := c.Projections(id); len(rows) != 1 {
		t.Fatalf("projection not restored: %+v", rows)
	}
	if _, err := c.Placement(ref.ItemID, project); !errors.Is(err, ErrNotFound) {
		t.Fatalf("project placement should be gone: %v", err)
	}
	if takeovers, _ := c.Takeovers(project); len(takeovers) != 0 {
		t.Fatalf("takeovers %+v", takeovers)
	}
}

func TestVersionFilesCarryContentModesAndLinks(t *testing.T) {
	c, ref, _, _ := placed(t)
	files, err := c.VersionFiles(ref.VersionID)
	if err != nil || len(files) != 2 {
		t.Fatalf("files %+v, %v", files, err)
	}
	if files[0].Path != "REFERENCE.md" || files[0].Link != "../shared/REFERENCE.md" || string(files[1].Content) != "# Release notes\n" || files[1].Mode != 0o644 {
		t.Fatalf("files %+v", files)
	}
	if latest, _ := c.LatestVersion(ref.ItemID); latest != ref.VersionID {
		t.Fatalf("latest %d", latest)
	}
	if item, _ := c.VersionOf(ref.VersionID); item != ref.ItemID {
		t.Fatalf("version of %d", item)
	}
	if info, err := c.ItemInfo(ref.ItemID); err != nil || info.Name != "release-notes" || len(info.Tools) != 3 {
		t.Fatalf("item info %+v, %v", info, err)
	}
	if v, err := c.VersionByDigest(ref.ItemID, Digest(files)); err != nil || v != ref.VersionID {
		t.Fatalf("by digest %d, %v", v, err)
	}
}
