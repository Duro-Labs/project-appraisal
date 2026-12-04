package environment

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"appraisal/internal/api"
	"appraisal/internal/catalog"
	"appraisal/internal/envfs"
)

const inlineStop = `,
    "Stop": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "echo done"
          }
        ]
      }
    ]`

func withInlineStop(settings string) string {
	return strings.Replace(settings, claudeTail, inlineStop+claudeTail, 1)
}

func runsGuard(t *testing.T, path, guard string) bool {
	t.Helper()
	entries, err := envfs.ListHookEntries([]byte(read(t, path)), envfs.HooksNested)
	if err != nil {
		t.Fatalf("%s mid-apply: %v", path, err)
	}
	return slices.ContainsFunc(entries, func(e envfs.HookEntryAt) bool { return e.Command == guard })
}

func TestHookTakeOverClaimsInPlaceAndNeverTurnsTheGuardsOff(t *testing.T) {
	h, guard, fmtHook := scannedHooks(t)
	mustWrite(t, h.settings, withInlineStop(claudeSettings(guard, fmtHook)), 0o644)
	codexBefore := read(t, h.codex)
	req := api.ActionRequest{Action: api.ActionTakeOver, Kind: "hook", WorkspaceID: h.global, DryRun: true}
	dry := h.ok(h.env.TakeOver(req))
	var ops []string
	for _, c := range dry.Changes {
		ops = append(ops, c.Op)
	}
	if got := strings.Join(ops, ","); strings.Count(got, "claim_entry") != 4 || strings.Count(got, "remove_entry") != 1 || strings.Count(got, "config") != 1 {
		t.Fatalf("dry ops %s", got)
	}
	h.env.opHook = func(i int, o op) error {
		if !runsGuard(t, h.settings, guard) || !runsGuard(t, h.codex, guard) {
			return fmt.Errorf("guard off before op %d %s", i, o.Kind)
		}
		return nil
	}
	req.DryRun = false
	res := h.ok(h.env.TakeOver(req))
	h.env.opHook = nil
	if read(t, h.settings) != claudeSettings(guard, fmtHook) || read(t, h.codex) != codexBefore {
		t.Fatalf("settings after take-over:\n%s", read(t, h.settings))
	}
	for key, tools := range map[string]string{"hook:no-squash-fixture.sh": "Claude,Codex", "hook:fmt-guard.sh": "Claude,Codex"} {
		p := h.placement(h.item(key), h.global)
		if p.State != "active" || strings.Join(p.Tools, ",") != tools {
			t.Fatalf("%s placement %+v", key, p)
		}
		if d := h.drift(p.ID); len(d) != 0 {
			t.Fatalf("%s drift %+v", key, d)
		}
	}
	if src, _ := h.c.ItemSource(h.item("hook:no-squash-fixture.sh")); src != guard {
		t.Fatalf("edit location %q, want the command's path %q", src, guard)
	}
	if tk, _ := h.c.Takeovers(h.global); !slices.ContainsFunc(tk, func(x catalog.Takeover) bool { return x.Kind == "hook" }) {
		t.Fatalf("takeovers %+v", tk)
	}
	h.ok(h.env.Restore(api.ActionRequest{Action: api.ActionRestoreBackup, Run: res.Run}))
	if read(t, h.settings) != withInlineStop(claudeSettings(guard, fmtHook)) {
		t.Fatal("restore did not put the inline entry back")
	}
	if _, err := h.c.Placement(h.item("hook:fmt-guard.sh"), h.global); err == nil {
		t.Fatal("restore left the take-over's placement")
	}
	if src, _ := h.c.ItemSource(h.item("hook:no-squash-fixture.sh")); src != "" {
		t.Fatalf("restore left the take-over's edit location %q", src)
	}
}

func TestHookTakeOverRefusesAnUnscannedScript(t *testing.T) {
	h, guard, fmtHook := scannedHooks(t)
	fresh := h.script("new-fixture-guard.sh", hookBody("new"))
	body := strings.Replace(claudeSettings(guard, fmtHook), claudeTail, strings.Replace(inlineStop, "echo done", fresh, 1)+claudeTail, 1)
	mustWrite(t, h.settings, body, 0o644)
	res, err := h.env.TakeOver(api.ActionRequest{Action: api.ActionTakeOver, Kind: "hook", WorkspaceID: h.global})
	want := h.settings + " Stop runs " + fresh + ", which is not in the catalog: run appraisal catalog scan first"
	if err != nil || res.Refused != want {
		t.Fatalf("unscanned script: %+v %v", res, err)
	}
	if read(t, h.settings) != body {
		t.Fatal("refused take-over wrote settings.json")
	}
}

func TestHookTakeOverRefusesAProjectAndLeavesCursorAlone(t *testing.T) {
	h, _, _ := scannedHooks(t)
	ws := h.project(t.TempDir())
	if res, _ := h.env.TakeOver(api.ActionRequest{Action: api.ActionTakeOver, Kind: "hook", WorkspaceID: ws, DryRun: true}); res.Refused != "only Global hooks can be taken over in this phase" {
		t.Fatalf("project: %+v", res)
	}
	cursor := "{\n  \"version\": 1,\n  \"hooks\": {\n    \"stop\": [\n      {\n        \"command\": \"./hooks/lint.sh\"\n      }\n    ]\n  }\n}\n"
	mustWrite(t, h.cursor, cursor, 0o644)
	res := h.ok(h.env.TakeOver(api.ActionRequest{Action: api.ActionTakeOver, Kind: "hook", WorkspaceID: h.global}))
	if !slices.Contains(res.Warnings, "Cursor hook entries in "+h.cursor+" are not managed yet; left in place") || read(t, h.cursor) != cursor {
		t.Fatalf("cursor: %+v", res.Warnings)
	}
}

func TestHookTakeOverSavesTheCurrentScript(t *testing.T) {
	h, _, _ := scannedHooks(t)
	mustWrite(t, filepath.Join(h.repo, "hooks", "fmt-guard.sh"), "#!/bin/sh\necho after the scan\n", 0o755)
	res := h.ok(h.env.TakeOver(api.ActionRequest{Action: api.ActionTakeOver, Kind: "hook", WorkspaceID: h.global}))
	if !slices.ContainsFunc(res.Changes, func(c api.Change) bool { return c.Op == "save_version" && strings.HasSuffix(c.Path, "fmt-guard.sh") }) {
		t.Fatalf("changes %+v", res.Changes)
	}
	item, _ := h.c.ItemInfo(h.item("hook:fmt-guard.sh"))
	if s, _ := h.env.sourceStatus(item); s.State != "same" || h.placement(item.ID, h.global).VersionID != s.VersionID {
		t.Fatalf("source %+v", s)
	}
}
