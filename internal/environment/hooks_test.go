package environment

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"appraisal/internal/api"
	"appraisal/internal/catalog"
	"appraisal/internal/envfs"
)

func scannedHooks(t *testing.T) (*hookHome, string, string) {
	h := newHookHome(t)
	guard := h.script("no-squash-fixture.sh", hookBody("guard"))
	fmtHook := h.script("fmt-guard.sh", hookBody("fmt"))
	mustWrite(t, h.settings, claudeSettings(guard, fmtHook), 0o644)
	mustWrite(t, h.codex, codexHooks(guard, fmtHook), 0o644)
	h.scan()
	return h, guard, fmtHook
}

func TestHookRoundTripRestoresTheConfigByteForByte(t *testing.T) {
	h, guard, fmtHook := scannedHooks(t)
	item := h.item("hook:fmt-guard.sh")
	h.setSource(item, fmtHook)
	without := claudeSettings(guard)
	mustWrite(t, h.settings, without, 0o644)
	activate := api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: item, Tools: []string{"Claude"}}
	res := h.ok(h.env.Activate(activate))
	if res.Run == "" || read(t, h.settings) != claudeSettings(guard, fmtHook) {
		t.Fatalf("activate wrote:\n%s", read(t, h.settings))
	}
	first := read(t, h.settings)
	h.ok(h.env.Deactivate(api.ActionRequest{Action: api.ActionDeactivate, ItemID: item, WorkspaceID: h.global}))
	if got := read(t, h.settings); got != without {
		t.Fatalf("deactivate left:\n%s", got)
	}
	h.ok(h.env.Activate(activate))
	if got := read(t, h.settings); got != first {
		t.Fatalf("reactivate wrote:\n%s", got)
	}
}

func TestHookActivateClaimsAnEntryAlreadyInPlace(t *testing.T) {
	h, _, fmtHook := scannedHooks(t)
	item := h.item("hook:fmt-guard.sh")
	h.setSource(item, fmtHook)
	before := read(t, h.settings)
	res := h.ok(h.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: item, Tools: []string{"Claude"}}))
	if len(res.Changes) != 1 || res.Changes[0].Op != "claim_entry" || len(res.Backups) != 0 {
		t.Fatalf("claim changes %+v backups %+v", res.Changes, res.Backups)
	}
	if read(t, h.settings) != before {
		t.Fatal("claim rewrote settings.json")
	}
	p := h.placement(item, h.global)
	rows, _ := h.c.ConfigEntries(p.ID)
	if len(rows) != 1 || !rows[0].Active || rows[0].Created != "" || rows[0].Event != "SessionStart" || rows[0].Matcher != "*" {
		t.Fatalf("rows %+v", rows)
	}
}

func TestHookActivateRefusals(t *testing.T) {
	h, _, fmtHook := scannedHooks(t)
	item := h.item("hook:fmt-guard.sh")
	refused := func(req api.ActionRequest) string {
		t.Helper()
		req.DryRun = true
		res, err := h.env.Activate(req)
		if err != nil {
			t.Fatal(err)
		}
		return res.Refused
	}
	global := api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: item, Tools: []string{"Claude"}}
	if got := refused(global); got != "fmt-guard.sh has no edit location: set its script first" {
		t.Fatalf("no edit location: %q", got)
	}
	h.setSource(item, fmtHook)
	cursor := global
	cursor.Tools = []string{"Cursor"}
	if got := refused(cursor); got != "fmt-guard.sh is not written for Cursor" {
		t.Fatalf("cursor tool: %q", got)
	}
	if _, why := h.env.hookTarget("Cursor", catalog.WorkspaceInfo{Global: true}); why != "Cursor hook entries are not supported yet" {
		t.Fatalf("cursor target: %q", why)
	}
	ws := h.project(t.TempDir())
	if got := refused(api.ActionRequest{Action: api.ActionAddToProject, ItemID: item, WorkspaceID: ws, Tools: []string{"Claude"}}); got != "project hook placements come in a later phase" {
		t.Fatalf("project: %q", got)
	}
	mustWrite(t, h.settings, `{"hooks":{},"hooks":{}}`, 0o644)
	if got := refused(global); got != h.settings+`: refused: duplicate key "hooks" at the top level` {
		t.Fatalf("duplicate key: %q", got)
	}
	mustWrite(t, h.settings, `{"hooks":{},}`, 0o644)
	if got := refused(global); !strings.HasSuffix(got, "trailing comma at offset 12") {
		t.Fatalf("trailing comma: %q", got)
	}
	real := h.settings + ".real"
	mustWrite(t, real, claudeSettings("/fixture/x.sh"), 0o644)
	os.Remove(h.settings)
	if err := os.Symlink(real, h.settings); err != nil {
		t.Fatal(err)
	}
	if got := refused(global); got != h.settings+" linked to "+real+": take over or unlink first" {
		t.Fatalf("linked settings: %q", got)
	}
}

func TestHookDeactivateRefusesAChangedEntry(t *testing.T) {
	h, _, fmtHook := scannedHooks(t)
	item := h.item("hook:fmt-guard.sh")
	h.setSource(item, fmtHook)
	h.ok(h.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: item, Tools: []string{"Claude"}}))
	edited := strings.Replace(read(t, h.settings), `"command": "`+fmtHook+`"`, `"command": "`+fmtHook+` --verbose"`, 1)
	mustWrite(t, h.settings, edited, 0o644)
	res, err := h.env.Deactivate(api.ActionRequest{Action: api.ActionDeactivate, ItemID: item, WorkspaceID: h.global})
	if err != nil || res.Refused != h.settings+" SessionStart * "+driftRefusal {
		t.Fatalf("changed entry: %+v %v", res, err)
	}
	if read(t, h.settings) != edited {
		t.Fatal("refused deactivate wrote settings.json")
	}
}

func TestHookApplyWritesEachConfigOnceAndRestoresOnFailure(t *testing.T) {
	h, guard, fmtHook := scannedHooks(t)
	item := h.item("hook:fmt-guard.sh")
	h.setSource(item, fmtHook)
	mustWrite(t, h.settings, claudeSettings(guard), 0o644)
	mustWrite(t, h.codex, codexHooks(guard), 0o644)
	claudeBefore, codexBefore := read(t, h.settings), read(t, h.codex)
	var configs []string
	h.env.opHook = func(i int, o op) error {
		if o.Kind == "config" {
			configs = append(configs, o.Path)
			if o.Path == h.codex {
				return errors.New("injected failure")
			}
		}
		return nil
	}
	if _, err := h.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: item, Tools: []string{"Claude", "Codex"}}); err == nil {
		t.Fatal("injected failure not reported")
	}
	if len(configs) != 2 || configs[0] != h.settings {
		t.Fatalf("config ops %v", configs)
	}
	if read(t, h.settings) != claudeBefore || read(t, h.codex) != codexBefore {
		t.Fatal("a failed apply left a config changed")
	}
	if _, err := h.c.Placement(item, h.global); err == nil {
		t.Fatal("a failed apply left a placement")
	}
}

func TestHookCodexChangeWarnsAboutTrust(t *testing.T) {
	h, guard, fmtHook := scannedHooks(t)
	item := h.item("hook:fmt-guard.sh")
	h.setSource(item, fmtHook)
	mustWrite(t, h.codex, codexHooks(guard), 0o644)
	res := h.ok(h.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: item, Tools: []string{"Codex"}}))
	if want := codexTrustWarning(h.codex, 1); len(res.Warnings) != 1 || res.Warnings[0] != want {
		t.Fatalf("warnings %q, want %q", res.Warnings, want)
	}
	if read(t, h.codex) != codexHooks(guard, fmtHook) {
		t.Fatalf("codex hooks:\n%s", read(t, h.codex))
	}
	mustWrite(t, h.codex, codexHooks(fmtHook, guard), 0o644)
	res = h.ok(h.env.Deactivate(api.ActionRequest{Action: api.ActionDeactivate, ItemID: item, WorkspaceID: h.global}))
	if want := codexTrustWarning(h.codex, 1); len(res.Warnings) != 1 || res.Warnings[0] != want {
		t.Fatalf("removal warnings %q", res.Warnings)
	}
}

func TestHookStaleConfigAbortsTheApply(t *testing.T) {
	h, guard, fmtHook := scannedHooks(t)
	item := h.item("hook:fmt-guard.sh")
	h.setSource(item, fmtHook)
	mustWrite(t, h.settings, claudeSettings(guard), 0o644)
	edited := strings.Replace(claudeSettings(guard), `"theme": "dark"`, `"theme": "light"`, 1)
	h.env.beforeApply = func() error { mustWrite(t, h.settings, edited, 0o644); return nil }
	_, err := h.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: item, Tools: []string{"Claude"}})
	if err == nil || !strings.Contains(err.Error(), "changed since planning") {
		t.Fatalf("stale apply: %v", err)
	}
	if read(t, h.settings) != edited {
		t.Fatal("the hand edit made meanwhile was lost")
	}
	_ = envfs.HooksNested
}
func TestHookUpdateFromSourceSavesAVersionWithoutWriting(t *testing.T) {
	h, _, fmtHook := scannedHooks(t)
	item := h.item("hook:fmt-guard.sh")
	h.setSource(item, fmtHook)
	h.ok(h.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: item, Tools: []string{"Claude"}}))
	settings := read(t, h.settings)
	mustWrite(t, filepath.Join(h.repo, "hooks", "fmt-guard.sh"), "#!/bin/sh\necho edited\n", 0o755)
	res := h.ok(h.env.UpdateFromSource(api.ActionRequest{Action: api.ActionUpdateFromSource, ItemID: item, WorkspaceID: h.global}))
	if len(res.Changes) != 1 || res.Changes[0].Op != "save_version" || len(res.Backups) != 0 {
		t.Fatalf("changes %+v backups %+v", res.Changes, res.Backups)
	}
	if read(t, h.settings) != settings {
		t.Fatal("a script edit rewrote settings.json")
	}
	versions, _ := h.c.Versions(item)
	if p := h.placement(item, h.global); len(versions) != 2 || p.VersionID != versions[1].ID {
		t.Fatalf("placement %+v versions %+v", p, versions)
	}
}

func TestHookUpdateFromSourceRetargetsAnEntryThatRunsAnotherCopy(t *testing.T) {
	h, guard, _ := scannedHooks(t)
	oldCopy := filepath.Join(h.homes.Claude, "hooks", "fmt-guard.sh")
	if err := os.MkdirAll(filepath.Dir(oldCopy), 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, oldCopy, hookBody("fmt"), 0o755)
	mustWrite(t, h.settings, claudeSettings(guard, "bash '"+oldCopy+"' session"), 0o644)
	h.scan()
	item := h.item("hook:fmt-guard.sh")
	h.ok(h.env.SetSource(api.ActionRequest{Action: api.ActionSetSource, ItemID: item, Path: oldCopy}))
	h.ok(h.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: item, Tools: []string{"Claude"}}))
	moved := h.script("fmt-guard.sh", "#!/bin/sh\necho moved\n")
	h.setSource(item, moved)
	h.ok(h.env.UpdateFromSource(api.ActionRequest{Action: api.ActionUpdateFromSource, ItemID: item, WorkspaceID: h.global}))
	if want := claudeSettings(guard, "bash '"+moved+"' session"); read(t, h.settings) != want {
		t.Fatalf("retarget wrote:\n%s", read(t, h.settings))
	}
	if d := h.drift(h.placement(item, h.global).ID); len(d) != 0 {
		t.Fatalf("drift after retarget: %+v", d)
	}
}

func TestHookChooseVersionIsRefused(t *testing.T) {
	h, _, fmtHook := scannedHooks(t)
	item := h.item("hook:fmt-guard.sh")
	h.setSource(item, fmtHook)
	h.ok(h.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: item, Tools: []string{"Claude"}}))
	p := h.placement(item, h.global)
	res, err := h.env.ChooseVersion(api.ActionRequest{Action: api.ActionChooseVersion, ItemID: item, WorkspaceID: h.global, VersionID: p.VersionID})
	if err != nil || res.Refused != "hook scripts run from their edit location; edit the script there and use Update from source" {
		t.Fatalf("choose version: %+v %v", res, err)
	}
}

func TestUpdateSourcesListsHookPlacements(t *testing.T) {
	h, _, fmtHook := scannedHooks(t)
	item := h.item("hook:fmt-guard.sh")
	h.setSource(item, fmtHook)
	h.ok(h.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: item, Tools: []string{"Claude"}}))
	mustWrite(t, filepath.Join(h.repo, "hooks", "fmt-guard.sh"), "#!/bin/sh\necho edited\n", 0o755)
	got, err := h.env.UpdateSources(true)
	if err != nil || len(got) != 1 || got[0].Item != "fmt-guard.sh" || got[0].Result.Refused != "" {
		t.Fatalf("updates %+v %v", got, err)
	}
}
