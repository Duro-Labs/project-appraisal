package environment

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"appraisal/internal/api"
	"appraisal/internal/envfs"
)

func TestPluginMakeGlobalWritesOneMember(t *testing.T) {
	h := newPluginHome(t, fixturePlugin, otherPlugin)
	item := h.pluginItem(fixturePlugin)
	mustWrite(t, h.settings, settingsWithHooksAndPlugin, 0o644)
	before := []byte(settingsWithHooksAndPlugin)
	hooksBefore, _ := envfs.ListHookEntries(before, envfs.HooksNested)
	res := h.ok(h.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: item}))
	after := []byte(read(t, h.settings))
	members, _ := envfs.ListSettingMembers(after, "enabledPlugins")
	if len(members) != 2 || members[1].Key != fixturePlugin || string(members[1].Value) != "true" {
		t.Fatalf("members %+v\n%s", members, after)
	}
	hooksAfter, _ := envfs.ListHookEntries(after, envfs.HooksNested)
	if len(hooksAfter) != len(hooksBefore) || !bytes.Equal(hooksAfter[0].Bytes, hooksBefore[0].Bytes) {
		t.Fatal("hook entries changed")
	}
	cut := bytes.Index(before, []byte(`"other@fixture-market": true`)) + len(`"other@fixture-market": true`)
	if !bytes.HasPrefix(after, before[:cut]) || !bytes.HasSuffix(after, before[cut:]) {
		t.Fatalf("bytes outside the member changed:\n%s", after)
	}
	ops := ""
	for _, c := range res.Changes {
		ops += c.Op + " "
	}
	if ops != "insert_setting config " {
		t.Fatalf("ops %q", ops)
	}
	p, _ := h.c.Placement(item, h.global)
	if rows, _ := h.c.SettingEntries(p.ID); len(rows) != 1 || rows[0].Config != h.settings || rows[0].Key != fixturePlugin || !rows[0].Active {
		t.Fatalf("rows %+v", rows)
	}
}

func TestPluginGlobalRoundTripIsByteIdentical(t *testing.T) {
	for name, original := range map[string]string{
		"with enabledPlugins":    settingsWithHooksAndPlugin,
		"without enabledPlugins": "{\n  \"theme\": \"dark\"\n}\n",
		"absent":                 "",
	} {
		t.Run(name, func(t *testing.T) {
			h := newPluginHome(t, fixturePlugin)
			item := h.pluginItem(fixturePlugin)
			if original != "" {
				mustWrite(t, h.settings, original, 0o600)
			}
			for range 2 {
				h.ok(h.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: item}))
				h.ok(h.env.Deactivate(api.ActionRequest{Action: api.ActionDeactivate, ItemID: item, WorkspaceID: h.global}))
				if original == "" {
					if exists(h.settings) {
						t.Fatal("created settings.json was left behind")
					}
					continue
				}
				if got := read(t, h.settings); got != original {
					t.Fatalf("after deactivate:\n%s", got)
				}
				if info, _ := os.Stat(h.settings); info.Mode().Perm() != 0o600 {
					t.Fatalf("mode %v", info.Mode())
				}
			}
		})
	}
}

func TestPluginProjectWritesLocalSettingsInEveryWorktree(t *testing.T) {
	h := newPluginHome(t, fixturePlugin)
	item := h.pluginItem(fixturePlugin)
	repo, worktree := repoWithWorktree(t)
	ws := h.project(repo, worktree)
	exclude := filepath.Join(repo, ".git", "info", "exclude")
	excludeBefore := read(t, exclude)
	h.ok(h.env.Activate(api.ActionRequest{Action: api.ActionAddToProject, ItemID: item, WorkspaceID: ws}))
	for _, dir := range []string{repo, worktree} {
		local := filepath.Join(dir, ".claude", "settings.local.json")
		if got := read(t, local); got != "{\n  \"enabledPlugins\": {\n    \""+fixturePlugin+"\": true\n  }\n}\n" {
			t.Fatalf("%s:\n%s", local, got)
		}
		if exists(filepath.Join(dir, ".claude", "settings.json")) {
			t.Fatal("wrote the shared settings.json")
		}
		if out := git(t, dir, "status", "--porcelain"); strings.TrimSpace(out) != "" {
			t.Fatalf("%s shows untracked files:\n%s", dir, out)
		}
	}
	if !strings.Contains(read(t, exclude), "/.claude/settings.local.json") {
		t.Fatalf("exclude block:\n%s", read(t, exclude))
	}
	h.ok(h.env.Deactivate(api.ActionRequest{Action: api.ActionDeactivate, ItemID: item, WorkspaceID: ws}))
	for _, dir := range []string{repo, worktree} {
		if exists(filepath.Join(dir, ".claude")) {
			t.Fatalf("%s/.claude left behind", dir)
		}
	}
	if got := read(t, exclude); strings.Contains(got, "settings.local.json") || !strings.HasPrefix(got, strings.TrimRight(excludeBefore, "\n")) {
		t.Fatalf("exclude after deactivate:\n%s", got)
	}
}

func TestPluginProjectRefusesTrackedLocalSettings(t *testing.T) {
	h := newPluginHome(t, fixturePlugin)
	item := h.pluginItem(fixturePlugin)
	repo, _ := repoWithWorktree(t)
	os.MkdirAll(filepath.Join(repo, ".claude"), 0o755)
	mustWrite(t, filepath.Join(repo, ".claude", "settings.local.json"), "{}\n", 0o644)
	git(t, repo, "add", ".claude/settings.local.json")
	git(t, repo, "commit", "-qm", "track local settings")
	ws := h.project(repo)
	res, err := h.env.Activate(api.ActionRequest{Action: api.ActionAddToProject, ItemID: item, WorkspaceID: ws, DryRun: true})
	if err != nil || !strings.Contains(res.Refused, ".claude/settings.local.json is tracked in git") {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestPluginRefusals(t *testing.T) {
	h := newPluginHome(t, otherPlugin)
	item := h.pluginItem(fixturePlugin)
	res, _ := h.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: item, DryRun: true})
	if !strings.Contains(res.Refused, fixturePlugin+" is not installed") {
		t.Fatalf("uninstalled: %q", res.Refused)
	}
	other := h.pluginItem(otherPlugin)
	res, _ = h.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: other, Tools: []string{"Claude", "Codex"}, DryRun: true})
	if !strings.Contains(res.Refused, "Codex: "+reasonPlugins) {
		t.Fatalf("Codex: %q", res.Refused)
	}
	mustWrite(t, h.settings, `{"enabledPlugins":{"other@fixture-market":false}}`, 0o644)
	res, _ = h.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: other, DryRun: true})
	if !strings.Contains(res.Refused, "by hand; adopt or remove it first") {
		t.Fatalf("hand-written false: %q", res.Refused)
	}
}

func TestPluginClaimsAnUnownedTrueInPlace(t *testing.T) {
	h := newPluginHome(t, otherPlugin)
	item := h.pluginItem(otherPlugin)
	mustWrite(t, h.settings, settingsWithHooksAndPlugin, 0o644)
	res := h.ok(h.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: item}))
	if len(res.Changes) != 1 || res.Changes[0].Op != "claim_setting" {
		t.Fatalf("changes %+v", res.Changes)
	}
	if read(t, h.settings) != settingsWithHooksAndPlugin {
		t.Fatal("claim wrote the file")
	}
}

func TestPluginRefusesLinkedClaudeHome(t *testing.T) {
	h := newPluginHome(t, fixturePlugin)
	item := h.pluginItem(fixturePlugin)
	real := filepath.Join(t.TempDir(), "real-claude")
	os.Rename(h.homes.Claude, real)
	os.Symlink(real, h.homes.Claude)
	res, err := h.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: item, DryRun: true})
	if err != nil || !strings.Contains(res.Refused, "linked to") {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestPluginStaleSettingsAbortTheApply(t *testing.T) {
	h := newPluginHome(t, fixturePlugin)
	item := h.pluginItem(fixturePlugin)
	mustWrite(t, h.settings, settingsWithHooksAndPlugin, 0o644)
	edited := strings.Replace(settingsWithHooksAndPlugin, `"theme": "dark"`, `"theme": "light"`, 1)
	h.env.beforeApply = func() error { mustWrite(t, h.settings, edited, 0o644); return nil }
	_, err := h.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: item})
	if err == nil || !strings.Contains(err.Error(), "changed since planning") {
		t.Fatalf("stale apply: %v", err)
	}
	if read(t, h.settings) != edited {
		t.Fatal("the hand edit made meanwhile was lost")
	}
	if p, err := h.c.Placement(item, h.global); err == nil && p.State == "active" {
		t.Fatal("placement saved after an aborted apply")
	}
}

func TestPluginDeactivateRefusesADefaultOnPlugin(t *testing.T) {
	h := newPluginHome(t, fixturePlugin)
	h.marketplace("fixture-market", "fixture-plugin", true)
	item := h.pluginItem(fixturePlugin)
	h.ok(h.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: item}))
	res, _ := h.env.Deactivate(api.ActionRequest{Action: api.ActionDeactivate, ItemID: item, WorkspaceID: h.global, DryRun: true})
	if !strings.Contains(res.Refused, "defaults to on") {
		t.Fatalf("%q", res.Refused)
	}
}

func TestNoPluginPlanTouchesCodex(t *testing.T) {
	h := newPluginHome(t, fixturePlugin)
	item := h.pluginItem(fixturePlugin)
	repo, worktree := repoWithWorktree(t)
	ws := h.project(repo, worktree)
	for _, req := range []api.ActionRequest{
		{Action: api.ActionMakeGlobal, ItemID: item, DryRun: true},
		{Action: api.ActionAddToProject, ItemID: item, WorkspaceID: ws, DryRun: true},
	} {
		res := h.ok(h.env.Activate(req))
		assertNoCodexPaths(t, h.homes.Codex, res)
	}
}

func assertNoCodexPaths(t *testing.T, codexHome string, res api.ActionResult) {
	t.Helper()
	for _, c := range res.Changes {
		if strings.HasPrefix(c.Path, codexHome) || strings.Contains(c.Path, string(filepath.Separator)+".codex"+string(filepath.Separator)) {
			t.Fatalf("plan touches Codex: %+v", c)
		}
	}
}

