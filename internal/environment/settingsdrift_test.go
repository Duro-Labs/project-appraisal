package environment

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"appraisal/internal/api"
	"appraisal/internal/envfs"
)

func (h *pluginHome) driftOf(item int64) []api.DriftFile {
	h.t.Helper()
	p, err := h.c.Placement(item, h.global)
	if err != nil {
		h.t.Fatal(err)
	}
	drift, err := h.env.Drift(p.ID)
	if err != nil {
		h.t.Fatal(err)
	}
	return drift
}

func TestPluginDriftStatuses(t *testing.T) {
	compact := strings.ReplaceAll(settingsWithHooksAndPlugin, "\"other@fixture-market\": true\n", "\"other@fixture-market\": true,\n    \""+fixturePlugin+"\":true\n")
	cases := map[string]struct {
		edit   func(string) string
		status string
	}{
		"missing":     {func(s string) string { return settingsWithHooksAndPlugin }, "missing"},
		"changed":     {func(s string) string { return strings.Replace(s, `"`+fixturePlugin+`": true`, `"`+fixturePlugin+`": false`, 1) }, "changed"},
		"respaced":    {func(s string) string { return compact }, ""},
		"unreadable":  {func(s string) string { return s + "}" }, "unreadable"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			h := newPluginHome(t, fixturePlugin, otherPlugin)
			mustWrite(t, h.settings, settingsWithHooksAndPlugin, 0o644)
			item := h.globalPlugin(fixturePlugin)
			if d := h.driftOf(item); len(d) != 0 {
				t.Fatalf("fresh drift %+v", d)
			}
			mustWrite(t, h.settings, c.edit(read(t, h.settings)), 0o644)
			d := h.driftOf(item)
			if c.status == "" {
				if len(d) != 0 {
					t.Fatalf("whitespace around a member is drift: %+v", d)
				}
				return
			}
			if len(d) != 1 || d[0].Status != c.status || !strings.Contains(d[0].Detail, "enabledPlugins · "+fixturePlugin) {
				t.Fatalf("drift %+v", d)
			}
		})
	}
}

func TestAdoptMissingOrChangedDropsOwnership(t *testing.T) {
	h := newPluginHome(t, fixturePlugin, otherPlugin)
	mustWrite(t, h.settings, settingsWithHooksAndPlugin, 0o644)
	item := h.globalPlugin(fixturePlugin)
	edited := strings.Replace(read(t, h.settings), `"`+fixturePlugin+`": true`, `"`+fixturePlugin+`": false`, 1)
	mustWrite(t, h.settings, edited, 0o644)
	h.ok(h.env.AdoptDrift(api.ActionRequest{Action: api.ActionAdoptDrift, ItemID: item, WorkspaceID: h.global}))
	if read(t, h.settings) != edited {
		t.Fatal("adopt wrote the file")
	}
	p, _ := h.c.Placement(item, h.global)
	if rows, _ := h.c.SettingEntries(p.ID); p.State != "inactive" || len(rows) != 0 {
		t.Fatalf("placement %+v rows %+v", p, rows)
	}
}

func TestAdoptReformattedRecordsBytesAndRevertWritesBack(t *testing.T) {
	h := newPluginHome(t, fixturePlugin, otherPlugin)
	mustWrite(t, h.settings, settingsWithHooksAndPlugin, 0o644)
	item := h.globalPlugin(fixturePlugin)
	written := read(t, h.settings)
	spaced := strings.Replace(written, `"`+fixturePlugin+`": true`, `"`+fixturePlugin+`": true `, 1)
	if spaced == written {
		t.Fatal("fixture edit did nothing")
	}
	mustWrite(t, h.settings, strings.Replace(written, `"`+fixturePlugin+`": true`, `"`+fixturePlugin+`": false`, 1), 0o644)
	h.ok(h.env.RevertDrift(api.ActionRequest{Action: api.ActionRevertDrift, ItemID: item, WorkspaceID: h.global}))
	if read(t, h.settings) != written {
		t.Fatalf("revert of changed:\n%s", read(t, h.settings))
	}
	mustWrite(t, h.settings, settingsWithHooksAndPlugin, 0o644)
	h.ok(h.env.RevertDrift(api.ActionRequest{Action: api.ActionRevertDrift, ItemID: item, WorkspaceID: h.global}))
	if read(t, h.settings) != written {
		t.Fatalf("revert of missing:\n%s", read(t, h.settings))
	}
	if d := h.driftOf(item); len(d) != 0 {
		t.Fatalf("drift after revert %+v", d)
	}
	res, _ := h.env.RevertDrift(api.ActionRequest{Action: api.ActionRevertDrift, ItemID: item, WorkspaceID: h.global})
	if res.Refused != "no drift to revert" {
		t.Fatalf("%q", res.Refused)
	}
}

func TestExclusionDriftShowsInTheWorkspaceAndReverts(t *testing.T) {
	h := newPluginHome(t, fixturePlugin)
	item := h.globalPlugin(fixturePlugin)
	repo, _ := repoWithWorktree(t)
	ws := h.project(repo)
	h.ok(h.env.Exclude(api.ActionRequest{Action: api.ActionExclude, ItemID: item, WorkspaceID: ws}))
	items, _ := h.env.WorkspaceItems(ws)
	if len(items) != 1 || items[0].State != "excluded" || items[0].Exclusion == nil || items[0].Exclusion.Paths[0] != local(repo) {
		t.Fatalf("items %+v", items)
	}
	written := read(t, local(repo))
	os.Remove(local(repo))
	items, _ = h.env.WorkspaceItems(ws)
	if items[0].State != "drift" || items[0].Exclusion.Drift[0].Status != "missing" {
		t.Fatalf("items %+v", items[0].Exclusion)
	}
	h.ok(h.env.RevertDrift(api.ActionRequest{Action: api.ActionRevertDrift, ItemID: item, WorkspaceID: ws, Kind: "exclusion"}))
	if read(t, local(repo)) != written {
		t.Fatalf("revert wrote:\n%s", read(t, local(repo)))
	}
	detail, err := h.env.Item(item)
	if err != nil || len(detail.Exclusions) != 1 || detail.Exclusions[0].State != "active" {
		t.Fatalf("detail exclusions %+v %v", detail.Exclusions, err)
	}
}

func TestHookEntriesStayByteIdenticalThroughPluginWrites(t *testing.T) {
	h := newPluginHome(t, fixturePlugin, otherPlugin)
	mustWrite(t, h.settings, settingsWithHooksAndPlugin, 0o644)
	before, _ := envfs.ListHookEntries([]byte(settingsWithHooksAndPlugin), envfs.HooksNested)
	item := h.globalPlugin(fixturePlugin)
	mustWrite(t, h.settings, strings.Replace(read(t, h.settings), `"`+fixturePlugin+`": true`, `"`+fixturePlugin+`": false`, 1), 0o644)
	h.ok(h.env.RevertDrift(api.ActionRequest{Action: api.ActionRevertDrift, ItemID: item, WorkspaceID: h.global}))
	res := h.ok(h.env.Deactivate(api.ActionRequest{Action: api.ActionDeactivate, ItemID: item, WorkspaceID: h.global}))
	if len(res.Changes) == 0 || res.Changes[0].Detail != "enabledPlugins · "+fixturePlugin+" (removed)" {
		t.Fatalf("changes %+v", res.Changes)
	}
	after, _ := envfs.ListHookEntries([]byte(read(t, h.settings)), envfs.HooksNested)
	if len(after) != len(before) || !bytes.Equal(after[0].Bytes, before[0].Bytes) {
		t.Fatal("hook entry bytes changed")
	}
	if read(t, h.settings) != settingsWithHooksAndPlugin {
		t.Fatal("file not back to its original bytes")
	}
}
