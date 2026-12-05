package environment

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"appraisal/internal/api"
	"appraisal/internal/envfs"
)

const twoPluginSettings = `{
  "enabledPlugins": {
    "fixture-plugin@fixture-market": true,
    "other@fixture-market": true,
    "off@fixture-market": false
  }
}
`

func TestTakeOverPluginsClaimsInPlaceWithoutWriting(t *testing.T) {
	h := newPluginHome(t, fixturePlugin, otherPlugin)
	a, b := h.pluginItem(fixturePlugin), h.pluginItem(otherPlugin)
	mustWrite(t, h.settings, twoPluginSettings, 0o644)
	res := h.ok(h.env.TakeOver(api.ActionRequest{Action: api.ActionTakeOver, WorkspaceID: h.global, Kind: "plugin"}))
	claims := 0
	for _, c := range res.Changes {
		if c.Op != "claim_setting" {
			t.Fatalf("unexpected op %+v", c)
		}
		claims++
	}
	if claims != 2 || len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "off@fixture-market to false; left in place") {
		t.Fatalf("changes %+v warnings %v", res.Changes, res.Warnings)
	}
	if read(t, h.settings) != twoPluginSettings {
		t.Fatal("take-over wrote settings.json")
	}
	for _, item := range []int64{a, b} {
		p, err := h.c.Placement(item, h.global)
		if err != nil || p.State != "active" {
			t.Fatalf("placement %+v %v", p, err)
		}
		if d := h.driftOf(item); len(d) != 0 {
			t.Fatalf("drift %+v", d)
		}
	}
	takeovers, _ := h.c.Takeovers(h.global)
	if len(takeovers) != 1 || takeovers[0].Kind != "plugin" {
		t.Fatalf("takeovers %+v", takeovers)
	}
	res, _ = h.env.TakeOver(api.ActionRequest{Action: api.ActionTakeOver, WorkspaceID: h.global, Kind: "plugin"})
	if res.Refused != "no unmanaged plugin switches to take over" {
		t.Fatalf("second take-over: %+v", res)
	}
	h.ok(h.env.Deactivate(api.ActionRequest{Action: api.ActionDeactivate, ItemID: a, WorkspaceID: h.global}))
	if strings.Contains(read(t, h.settings), fixturePlugin) {
		t.Fatal("deactivating a claimed plugin left its key")
	}
}

func TestTakeOverPluginsRefusesAnUncataloguedKey(t *testing.T) {
	h := newPluginHome(t, fixturePlugin, otherPlugin)
	h.pluginItem(fixturePlugin)
	mustWrite(t, h.settings, twoPluginSettings, 0o644)
	res, err := h.env.TakeOver(api.ActionRequest{Action: api.ActionTakeOver, WorkspaceID: h.global, Kind: "plugin"})
	if err != nil || !strings.Contains(res.Refused, "enables other@fixture-market, which is not an installed catalog plugin") {
		t.Fatalf("%+v %v", res, err)
	}
	if p, err := h.c.Placement(mustID(t, h, "plugin:"+fixturePlugin), h.global); err == nil {
		t.Fatalf("refused take-over saved %+v", p)
	}
}

func TestTakeOverPluginsOnlyGlobal(t *testing.T) {
	h := newPluginHome(t)
	repo, _ := repoWithWorktree(t)
	res, _ := h.env.TakeOver(api.ActionRequest{Action: api.ActionTakeOver, WorkspaceID: h.project(repo), Kind: "plugin"})
	if res.Refused != "only Global plugins can be taken over in this phase" {
		t.Fatalf("%q", res.Refused)
	}
}

func mustID(t *testing.T, h *pluginHome, key string) int64 {
	t.Helper()
	id, err := h.c.ItemIDByKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestTakeOverPluginsKeepsHookOwnership(t *testing.T) {
	h, _, _ := scannedHooks(t)
	h.ok(h.env.TakeOver(api.ActionRequest{Action: api.ActionTakeOver, WorkspaceID: h.global, Kind: "hook"}))
	ph := &pluginHome{fixture: h.fixture, settings: h.settings}
	os.MkdirAll(filepath.Join(h.homes.Claude, "plugins"), 0o755)
	mustWrite(t, filepath.Join(h.homes.Claude, "plugins", "installed_plugins.json"), `{"version":2,"plugins":{"`+fixturePlugin+`":[{"scope":"user","installPath":"/fixture/p"}]}}`, 0o644)
	ph.pluginItem(fixturePlugin)
	withPlugin, _, err := envfs.SetSettingMember([]byte(read(t, h.settings)), "enabledPlugins", fixturePlugin, []byte("true"))
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, h.settings, string(withPlugin), 0o644)
	hooks := h.item("hook:fmt-guard.sh")
	p, _ := h.c.Placement(hooks, h.global)
	before, _ := h.c.ConfigEntries(p.ID)
	h.ok(h.env.TakeOver(api.ActionRequest{Action: api.ActionTakeOver, WorkspaceID: h.global, Kind: "plugin"}))
	if read(t, h.settings) != string(withPlugin) {
		t.Fatal("plugin take-over wrote settings.json")
	}
	after, _ := h.c.ConfigEntries(p.ID)
	if len(after) == 0 || len(after) != len(before) {
		t.Fatalf("hook rows %d → %d", len(before), len(after))
	}
	if d, _ := h.env.Drift(p.ID); len(d) != 0 {
		t.Fatalf("hook drift %+v", d)
	}
	takeovers, _ := h.c.Takeovers(h.global)
	if len(takeovers) != 2 {
		t.Fatalf("takeovers %+v", takeovers)
	}
}
