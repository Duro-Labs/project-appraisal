package scan

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestOversizedTopLevelRuleKeepsItsHash(t *testing.T) {
	root := t.TempDir()
	content := bytes.Repeat([]byte("x"), MaxContent+1)
	if err := os.WriteFile(filepath.Join(root, "RULES.md"), content, 0o600); err != nil {
		t.Fatal(err)
	}
	items, err := List(Config{SharedHome: root})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Hash != Hash(content) || items[0].Error != ErrTooLarge.Error() {
		t.Fatalf("large rule: %+v", items)
	}
}

func TestHookEntriesReadsConfigShapes(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "guard.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	canonical, err := filepath.EvalSymlinks(script)
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct{ tool, body, event, matcher string }{
		"wrapped": {"Codex", `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"command":"` + script + `"}]}]}}`, "PreToolUse", "Bash"},
		"bare":    {"Claude", `{"PreToolUse":[{"matcher":"Write|Edit","hooks":[{"command":"bash '` + script + `' x"}]}]}`, "PreToolUse", "Write|Edit"},
		"cursor":  {"Cursor", `{"version":1,"hooks":{"afterFileEdit":[{"command":"./guard.sh"}]}}`, "afterFileEdit", ""},
	}
	for name, tc := range cases {
		got := HookEntries(tc.tool, filepath.Join(root, "hooks.json"), []byte(tc.body))
		if len(got) != 1 || got[0].Event != tc.event || got[0].Matcher != tc.matcher || !slices.Equal(got[0].Scripts, []string{canonical}) || !json.Valid(got[0].Entry) {
			t.Fatalf("%s: %+v", name, got)
		}
	}
	if got := HookEntries("Claude", "x", []byte(`{"hooks":{"Stop":[{"hooks":[{"command":"jq . >/dev/null"}]}]}}`)); len(got) != 1 || len(got[0].Scripts) != 0 {
		t.Fatalf("inline command: %+v", got)
	}
	if got := HookEntries("Claude", "x", []byte("not json")); got != nil {
		t.Fatalf("invalid JSON: %+v", got)
	}
}

func TestInstalledPluginsAndBundleHelpers(t *testing.T) {
	root := t.TempDir()
	plugins := filepath.Join(root, "plugins")
	if err := os.MkdirAll(plugins, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(plugins, "installed_plugins.json"), []byte(`{"plugins":{"tidy@example-market":[{"scope":"user","installPath":"/p/tidy/1.0.0"}]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "settings.json"), []byte(`{"enabledPlugins":{"tidy@example-market":true}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got := InstalledPlugins(root)
	if len(got) != 1 || got[0].Key != "tidy@example-market" || got[0].InstallPath != "/p/tidy/1.0.0" || !got[0].Enabled {
		t.Fatalf("plugins: %+v", got)
	}
	if !SkipInBundle(".venv") || SkipInBundle("scripts") || !HookFile("x.sh") || HookFile("hooks.json") {
		t.Fatal("helpers")
	}
}

func TestClaudeProjectNameMatchesSeedScript(t *testing.T) {
	if got := ClaudeProjectName("/tmp/x.y/z_w"); got != "-tmp-x-y-z-w" {
		t.Fatalf("ClaudeProjectName = %q", got)
	}
}
