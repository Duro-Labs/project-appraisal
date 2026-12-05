package catalog

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"appraisal/internal/store"
)

func putPlugin(t *testing.T, c *Catalog, name string) Ref {
	t.Helper()
	src, err := c.AddSource(Source{Kind: "scan", Label: "this machine"})
	if err != nil {
		t.Fatal(err)
	}
	ref, err := c.PutVersion(NewVersion{Key: "plugin:" + name, Kind: "plugin", Name: name, Tools: []string{"Claude"},
		Files: []File{{Path: ".claude-plugin/plugin.json", Mode: 0o644, Content: []byte(`{"name":"x"}`)}}, Origin: Origin{SourceID: src, Path: "/fixture/" + name}})
	if err != nil {
		t.Fatal(err)
	}
	return ref
}

func TestMigrationEightUpgradesAVersionFiveDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "appraisal.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	db := st.DB()
	saved := migrations
	migrations = migrations[:5]
	defer func() { migrations = saved }()
	if _, err := Open(db); err != nil {
		t.Fatal(err)
	}
	migrations = saved
	var before string
	db.QueryRow(`SELECT sql FROM sqlite_master WHERE name='catalog_config_entries'`).Scan(&before)
	c, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	var after string
	c.db.QueryRow(`SELECT sql FROM sqlite_master WHERE name='catalog_config_entries'`).Scan(&after)
	if before == "" || before != after {
		t.Fatalf("catalog_config_entries changed:\n%s\n%s", before, after)
	}
	var n int
	c.db.QueryRow(`SELECT COUNT(*) FROM catalog_migrations WHERE version=8`).Scan(&n)
	if n != 1 {
		t.Fatal("migration 8 not recorded")
	}
}

func TestSettingOwnerIsUniqueAcrossPlacementsAndExclusions(t *testing.T) {
	c := openTest(t)
	a, b := putPlugin(t, c, "a@m"), putPlugin(t, c, "b@m")
	global, _ := c.GlobalWorkspace()
	project, _ := c.PutWorkspace(Workspace{Path: "/fixture/ws", Name: "ws"})
	row := SettingEntry{Tool: "Claude", Config: "/fixture/settings.json", Setting: "enabledPlugins", Key: "a@m", Value: "true", Active: true}
	pa, err := c.SavePlacement(PlacementChange{Placement: Placement{ItemID: a.ItemID, WorkspaceID: global, State: "active", VersionID: a.VersionID}, Settings: []SettingEntry{row}})
	if err != nil {
		t.Fatal(err)
	}
	if owner, err := c.SettingOwner(row.Config, row.Setting, row.Key); err != nil || owner.PlacementID != pa || owner.ExclusionID != 0 {
		t.Fatalf("owner %+v %v", owner, err)
	}
	if _, err := c.SavePlacement(PlacementChange{Placement: Placement{ItemID: b.ItemID, WorkspaceID: global, State: "active", VersionID: b.VersionID}, Settings: []SettingEntry{row}}); err == nil {
		t.Fatal("two placements own one member")
	}
	if _, err := c.SaveExclusion(ExclusionChange{Exclusion: Exclusion{ItemID: b.ItemID, WorkspaceID: project, State: "active"}, Settings: []SettingEntry{row}}); err == nil {
		t.Fatal("an exclusion took a member a placement owns")
	}
	p, _ := c.PlacementByID(pa)
	if _, err := c.SavePlacement(PlacementChange{Placement: p}); err != nil {
		t.Fatal(err)
	}
	if got, _ := c.SettingEntries(pa); len(got) != 1 {
		t.Fatalf("nil Settings dropped rows: %+v", got)
	}
}

func TestSettingRowNeedsExactlyOneOwner(t *testing.T) {
	c := openTest(t)
	for _, ids := range [][2]any{{nil, nil}, {1, 1}} {
		_, err := c.db.Exec(`INSERT INTO catalog_setting_entries(placement_id, exclusion_id, tool, config, setting, key, value) VALUES(?,?,'Claude','/c','enabledPlugins','k','true')`, ids[0], ids[1])
		if err == nil {
			t.Fatalf("row with owners %v accepted", ids)
		}
	}
}

func TestSnapshotRoundTripsExclusionsAndSettings(t *testing.T) {
	c := openTest(t)
	a := putPlugin(t, c, "a@m")
	global, _ := c.GlobalWorkspace()
	project, _ := c.PutWorkspace(Workspace{Path: "/fixture/ws", Name: "ws"})
	if _, err := c.SavePlacement(PlacementChange{Placement: Placement{ItemID: a.ItemID, WorkspaceID: global, State: "active", VersionID: a.VersionID},
		Settings: []SettingEntry{{Tool: "Claude", Config: "/fixture/settings.json", Setting: "enabledPlugins", Key: "a@m", Value: "true", Active: true}}}); err != nil {
		t.Fatal(err)
	}
	keys := []PlacementKey{{ItemID: a.ItemID, WorkspaceID: global}, {ItemID: a.ItemID, WorkspaceID: project}}
	before, err := c.SnapshotPlacements(keys, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(before.Exclusions) != 0 || len(before.Settings) != 1 {
		t.Fatalf("before %+v", before)
	}
	local := SettingEntry{Tool: "Claude", Config: "/fixture/ws/.claude/settings.local.json", Setting: "enabledPlugins", Key: "a@m", Value: "false", Created: "file", Active: true}
	if _, err := c.SaveExclusion(ExclusionChange{Exclusion: Exclusion{ItemID: a.ItemID, WorkspaceID: project, State: "active", Tools: []string{"Claude"}},
		Settings: []SettingEntry{local}, Excludes: []Exclude{{GitCommon: "/fixture/ws/.git", Pattern: "/.claude/settings.local.json"}}}); err != nil {
		t.Fatal(err)
	}
	if got, _ := c.ExcludePatterns("/fixture/ws/.git"); len(got) != 1 || got[0] != "/.claude/settings.local.json" {
		t.Fatalf("exclude patterns %v", got)
	}
	after, _ := c.SnapshotPlacements(keys, nil)
	if len(after.Exclusions) != 1 || len(after.Settings) != 2 || len(after.ExclusionExcludes) != 1 {
		t.Fatalf("after %+v", after)
	}
	if err := c.RestoreSnapshot(before); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Exclusion(a.ItemID, project); err != ErrNotFound {
		t.Fatalf("exclusion survived restore: %v", err)
	}
	if got, _ := c.ExcludePatterns("/fixture/ws/.git"); len(got) != 0 {
		t.Fatalf("exclude patterns survived restore: %v", got)
	}
	if err := c.RestoreSnapshot(after); err != nil {
		t.Fatal(err)
	}
	x, err := c.Exclusion(a.ItemID, project)
	if err != nil || x.State != "active" {
		t.Fatalf("exclusion %+v %v", x, err)
	}
	if got, _ := c.ExclusionSettings(x.ID); len(got) != 1 || got[0].Created != "file" || got[0].Value != "false" {
		t.Fatalf("exclusion rows %+v", got)
	}
}

func TestPlacementRunsWithoutSettingsStoreNoNewKeys(t *testing.T) {
	c := openTest(t)
	skill := putSkill(t, c, "release-notes", "# v1\n")
	global, _ := c.GlobalWorkspace()
	if _, err := c.SavePlacement(PlacementChange{Placement: Placement{ItemID: skill.ItemID, WorkspaceID: global, State: "active", VersionID: skill.VersionID}}); err != nil {
		t.Fatal(err)
	}
	snap, _ := c.SnapshotPlacements([]PlacementKey{{ItemID: skill.ItemID, WorkspaceID: global}}, nil)
	body, _ := json.Marshal(snap)
	for _, key := range []string{"Exclusions", "Settings", "ExclusionExcludes"} {
		if strings.Contains(string(body), `"`+key+`"`) {
			t.Fatalf("skill snapshot mentions %s: %s", key, body)
		}
	}
}

func TestRestoreOfAHookRunStoredBefore4eStillRestores(t *testing.T) {
	c := openTest(t)
	hook := putHook(t, c, "a.sh")
	global, _ := c.GlobalWorkspace()
	stored := `{"Keys":[{"ItemID":` + itoa(hook.ItemID) + `,"WorkspaceID":` + itoa(global) + `}],"Workspaces":null,"Placements":[{"ID":7,"ItemID":` + itoa(hook.ItemID) + `,"WorkspaceID":` + itoa(global) + `,"VersionID":` + itoa(hook.VersionID) + `,"State":"active","Tools":["Claude"],"UpdatedAt":1,"Pinned":false}],"Projections":null,"Excludes":null,"Takeovers":null,"Entries":[{"PlacementID":7,"Tool":"Claude","Config":"/fixture/settings.json","Event":"Stop","Matcher":"","Entry":"{}","Created":"","Active":true}]}`
	var s Snapshot
	if err := json.Unmarshal([]byte(stored), &s); err != nil {
		t.Fatal(err)
	}
	if err := c.RestoreSnapshot(s); err != nil {
		t.Fatal(err)
	}
	if got, _ := c.ConfigEntries(7); len(got) != 1 {
		t.Fatalf("entries %+v", got)
	}
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }
