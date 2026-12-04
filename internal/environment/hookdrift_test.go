package environment

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"appraisal/internal/api"
)

func claimedFmt(t *testing.T) (*hookHome, int64, string, string, string) {
	h, guard, fmtHook := scannedHooks(t)
	item := h.item("hook:fmt-guard.sh")
	h.setSource(item, fmtHook)
	h.ok(h.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: item, Tools: []string{"Claude"}}))
	return h, item, guard, fmtHook, read(t, h.settings)
}

func TestHookDriftStatuses(t *testing.T) {
	h, item, guard, fmtHook, clean := claimedFmt(t)
	p := h.placement(item, h.global)
	if d := h.drift(p.ID); d == nil || len(d) != 0 {
		t.Fatalf("fresh claim drifts: %+v", d)
	}
	check := func(label, body, want string) {
		t.Helper()
		mustWrite(t, h.settings, body, 0o644)
		d := h.drift(p.ID)
		if len(d) != 1 || d[0].Status != want || d[0].Path != h.settings {
			t.Fatalf("%s: %+v", label, d)
		}
	}
	check("changed", strings.Replace(clean, `"command": "`+fmtHook+`"`, `"command": "`+fmtHook+` --verbose"`, 1), "changed")
	var compact bytes.Buffer
	json.Compact(&compact, []byte(clean))
	check("reformatted", compact.String()+"\n", "reformatted")
	check("missing", claudeSettings(guard), "missing")
	check("duplicated", strings.Replace(clean, "          }\n        ]\n      }\n    ]\n  },", "          },\n          {\n            \"type\": \"command\",\n            \"command\": \""+fmtHook+"\"\n          }\n        ]\n      }\n    ]\n  },", 1), "duplicated")
	check("unreadable", `{"hooks":{},}`, "unreadable")
	if d := h.drift(p.ID); d[0].Detail == "" {
		t.Fatal("drift without detail")
	}
}

func TestHookAdoptRecordsTheEditedEntryWithoutWriting(t *testing.T) {
	h, item, _, fmtHook, clean := claimedFmt(t)
	edited := strings.Replace(clean, `"command": "`+fmtHook+`"`, `"command": "`+fmtHook+` --verbose"`, 1)
	mustWrite(t, h.settings, edited, 0o644)
	res := h.ok(h.env.AdoptDrift(api.ActionRequest{Action: api.ActionAdoptDrift, ItemID: item, WorkspaceID: h.global}))
	if len(res.Backups) != 0 || read(t, h.settings) != edited {
		t.Fatalf("adopt wrote: %+v", res)
	}
	p := h.placement(item, h.global)
	if d := h.drift(p.ID); len(d) != 0 {
		t.Fatalf("drift after adopt: %+v", d)
	}
	versions, _ := h.c.Versions(item)
	if len(versions) != 1 {
		t.Fatal("adopting an entry saved a script version")
	}
}

func TestHookRevertWritesTheRecordedEntryBack(t *testing.T) {
	h, item, guard, fmtHook, clean := claimedFmt(t)
	mustWrite(t, h.settings, strings.Replace(clean, `"command": "`+fmtHook+`"`, `"command": "`+fmtHook+` --verbose"`, 1), 0o644)
	h.ok(h.env.RevertDrift(api.ActionRequest{Action: api.ActionRevertDrift, ItemID: item, WorkspaceID: h.global}))
	if read(t, h.settings) != clean {
		t.Fatalf("revert changed:\n%s", read(t, h.settings))
	}
	mustWrite(t, h.settings, claudeSettings(guard), 0o644)
	h.ok(h.env.RevertDrift(api.ActionRequest{Action: api.ActionRevertDrift, ItemID: item, WorkspaceID: h.global}))
	if read(t, h.settings) != clean {
		t.Fatalf("revert of a missing entry:\n%s", read(t, h.settings))
	}
}

func TestHookAdoptMissingDeactivatesThePlacement(t *testing.T) {
	h, item, guard, _, _ := claimedFmt(t)
	mustWrite(t, h.settings, claudeSettings(guard), 0o644)
	h.ok(h.env.AdoptDrift(api.ActionRequest{Action: api.ActionAdoptDrift, ItemID: item, WorkspaceID: h.global}))
	if p := h.placement(item, h.global); p.State != "inactive" {
		t.Fatalf("placement %+v", p)
	}
}

func TestHookRevertRemovesDuplicateRunningTheSameScript(t *testing.T) {
	h, item, _, fmtHook, clean := claimedFmt(t)
	duplicate := strings.Replace(clean, "          }\n        ]\n      }\n    ]\n  },", "          },\n          {\n            \"type\": \"command\",\n            \"command\": \""+fmtHook+"\"\n          }\n        ]\n      }\n    ]\n  },", 1)
	mustWrite(t, h.settings, duplicate, 0o644)
	if d := h.drift(h.placement(item, h.global).ID); len(d) != 1 || d[0].Status != "duplicated" {
		t.Fatalf("duplicate status %+v", d)
	}
	h.ok(h.env.RevertDrift(api.ActionRequest{Action: api.ActionRevertDrift, ItemID: item, WorkspaceID: h.global}))
	if got := read(t, h.settings); got != clean {
		t.Fatalf("revert duplicate:\n%s", got)
	}
}

func TestHookItemShowsOwnedConfigPath(t *testing.T) {
	h, item, _, _, _ := claimedFmt(t)
	detail, err := h.env.Item(item)
	if err != nil || len(detail.Placements) != 1 || len(detail.Placements[0].Paths) != 1 || detail.Placements[0].Paths[0] != h.settings {
		t.Fatalf("placement paths %+v %v", detail.Placements, err)
	}
	if len(detail.Placements[0].Locations) != 1 || detail.Placements[0].Locations[0] != "Claude" {
		t.Fatalf("placement locations %+v", detail.Placements[0].Locations)
	}
}
