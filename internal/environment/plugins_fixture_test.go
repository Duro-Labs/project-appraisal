package environment

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"appraisal/internal/catalog"
)

const (
	fixturePlugin = "fixture-plugin@fixture-market"
	otherPlugin   = "other@fixture-market"
)

const settingsWithHooksAndPlugin = `{
  "model": "x",
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "Bash",
        "hooks": [
          {
            "type": "command",
            "command": "/fixture/a.sh"
          }
        ]
      }
    ]
  },
  "enabledPlugins": {
    "other@fixture-market": true
  },
  "theme": "dark"
}
`

type pluginHome struct {
	*fixture
	settings string
}

func newPluginHome(t *testing.T, installed ...string) *pluginHome {
	t.Helper()
	f := newFixture(t)
	plugins := map[string][]map[string]any{}
	for _, id := range installed {
		plugins[id] = []map[string]any{{"scope": "user", "installPath": filepath.Join(f.home, "plugin-cache", id), "version": "1.0.0"}}
	}
	body, _ := json.Marshal(map[string]any{"version": 2, "plugins": plugins})
	os.MkdirAll(filepath.Join(f.homes.Claude, "plugins"), 0o755)
	mustWrite(t, filepath.Join(f.homes.Claude, "plugins", "installed_plugins.json"), string(body), 0o644)
	return &pluginHome{fixture: f, settings: filepath.Join(f.homes.Claude, "settings.json")}
}

func (h *pluginHome) pluginItem(id string) int64 {
	h.t.Helper()
	ref, err := h.c.PutVersion(catalog.NewVersion{Key: "plugin:" + id, Kind: "plugin", Name: id, Tools: []string{"Claude"},
		Files:  []catalog.File{{Path: ".claude-plugin/plugin.json", Mode: 0o644, Content: []byte(`{"name":"` + id + `"}`)}},
		Origin: catalog.Origin{SourceID: h.src, Path: "/fixture/" + id}})
	if err != nil {
		h.t.Fatal(err)
	}
	return ref.ItemID
}

func (h *pluginHome) marketplace(market, plugin string, defaultEnabled bool) {
	h.t.Helper()
	dir := filepath.Join(h.home, "markets", market)
	os.MkdirAll(filepath.Join(dir, ".claude-plugin"), 0o755)
	body, _ := json.Marshal(map[string]any{"name": market, "plugins": []map[string]any{{"name": plugin, "source": "./" + plugin, "defaultEnabled": defaultEnabled}}})
	mustWrite(h.t, filepath.Join(dir, ".claude-plugin", "marketplace.json"), string(body), 0o644)
	known, _ := json.Marshal(map[string]any{market: map[string]any{"installLocation": dir}})
	mustWrite(h.t, filepath.Join(h.homes.Claude, "plugins", "known_marketplaces.json"), string(known), 0o644)
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}
