package environment

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"appraisal/internal/api"
	"appraisal/internal/catalog"
)

const styleNotes = "---\nname: Testing style\ndescription: Prefer table tests\n---\nUse table tests.\n"
const ciNotes = "---\nname: CI flake\n---\nThe e2e job retries once.\n"

func (h *memHome) seed() string {
	h.t.Helper()
	h.write("deploy-notes.md", deployNotes)
	h.write("testing-style.md", styleNotes)
	h.write("ci-flake.md", ciNotes)
	index := "# Memory\n" + deployLine + "\n- [Style](testing-style.md) — a session's words\nAsk before deploying on Fridays.\n- [CI](ci-flake.md)\n"
	h.write("MEMORY.md", index)
	h.scan(h.repo)
	return index
}

func (h *memHome) takeOver(dry bool) api.ActionResult {
	h.t.Helper()
	return h.ok(h.env.TakeOver(api.ActionRequest{Action: api.ActionTakeOver, Kind: "memory", WorkspaceID: h.ws, DryRun: dry}))
}

func (h *memHome) itemAt(name string) int64 {
	h.t.Helper()
	items, err := h.c.Items(catalog.ItemFilter{Kind: "memory"})
	if err != nil {
		h.t.Fatal(err)
	}
	for _, it := range items {
		if it.Name == name {
			return it.ID
		}
	}
	h.t.Fatalf("no memory item %s", name)
	return 0
}

func TestTakeOverClaimsWithoutWriting(t *testing.T) {
	h := newMemHome(t)
	h.seed()
	h.write("unscanned.md", "written after the scan\n")
	before := tree(t, h.dir)
	res := h.takeOver(false)
	sameTree(t, "folder", before, tree(t, h.dir))
	ops := map[string]int{}
	for _, c := range res.Changes {
		ops[c.Op]++
	}
	if ops["claim_memory"] != 3 || ops["claim_line"] != 3 || len(ops) != 2 || len(res.Backups) != 0 {
		t.Fatalf("changes %+v", res.Changes)
	}
	if !strings.Contains(strings.Join(res.Warnings, "\n"), "unscanned.md") {
		t.Fatalf("warnings %q", res.Warnings)
	}
	for _, name := range []string{"deploy-notes.md", "testing-style.md", "ci-flake.md"} {
		p, drift := h.placed(h.itemAt(name))
		if p.State != "active" || len(drift) != 0 {
			t.Fatalf("%s: %+v %+v", name, p, drift)
		}
	}
	if _, err := h.c.ProjectionAt(filepath.Join(h.dir, "unscanned.md")); !errors.Is(err, catalog.ErrNotFound) {
		t.Fatalf("unscanned file claimed: %v", err)
	}
	if res, _ := h.env.TakeOver(api.ActionRequest{Action: api.ActionTakeOver, Kind: "memory", WorkspaceID: h.ws}); !strings.Contains(res.Refused, "no unmanaged memories") {
		t.Fatalf("second take-over %+v", res)
	}
}

func TestTakeOverSavesEditedMemory(t *testing.T) {
	h := newMemHome(t)
	h.seed()
	h.write("ci-flake.md", ciNotes+"Edited after the scan.\n")
	res := h.takeOver(false)
	if !strings.Contains(changeOps(res), "save_version") {
		t.Fatalf("changes %+v", res.Changes)
	}
	p, drift := h.placed(h.itemAt("ci-flake.md"))
	files, _ := h.c.VersionFiles(p.VersionID)
	if len(drift) != 0 || string(files[0].Content) != ciNotes+"Edited after the scan.\n" {
		t.Fatalf("drift %+v content %q", drift, files[0].Content)
	}
}

func changeOps(res api.ActionResult) string {
	var out []string
	for _, c := range res.Changes {
		out = append(out, c.Op)
	}
	return strings.Join(out, ",")
}

func TestTakeOverThenDeactivateLeavesOthers(t *testing.T) {
	h := newMemHome(t)
	index := h.seed()
	h.takeOver(false)
	h.remove(h.itemAt("testing-style.md"), false)
	if _, err := os.Stat(filepath.Join(h.dir, "testing-style.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("file kept: %v", err)
	}
	want := strings.Replace(index, "- [Style](testing-style.md) — a session's words\n", "", 1)
	if got := h.read("MEMORY.md"); got != want {
		t.Fatalf("index %q, want %q", got, want)
	}
	if h.read("deploy-notes.md") != deployNotes || h.read("ci-flake.md") != ciNotes {
		t.Fatal("other memories changed")
	}
	h.add(h.itemAt("testing-style.md"), false)
	if got := h.read("MEMORY.md"); got != index {
		t.Fatalf("index after re-adding %q", got)
	}
}

func TestTakeOverRefusesStalePlan(t *testing.T) {
	h := newMemHome(t)
	h.seed()
	h.env.opHook = func(i int, o op) error {
		if o.Kind == "claim_line" {
			return os.WriteFile(h.index, []byte("rewritten by a session\n"), 0o644)
		}
		return nil
	}
	if _, err := h.env.TakeOver(api.ActionRequest{Action: api.ActionTakeOver, Kind: "memory", WorkspaceID: h.ws}); err == nil {
		t.Fatal("took over a changed index")
	}
	if ps, _ := h.c.Placements(catalog.PlacementFilter{WorkspaceID: h.ws}); len(ps) != 0 {
		t.Fatalf("placements %+v", ps)
	}
	if got := h.read("MEMORY.md"); got != "rewritten by a session\n" {
		t.Fatalf("index %q", got)
	}
}

func TestTakeOverAcrossWorktreesUsesOneFolder(t *testing.T) {
	h := newMemHome(t)
	h.seed()
	res := h.takeOver(true)
	if strings.Count(changeOps(res), "claim_memory") != 3 {
		t.Fatalf("changes %+v", res.Changes)
	}
}

func TestRestoreUndoesTakeOver(t *testing.T) {
	h := newMemHome(t)
	h.seed()
	res := h.takeOver(false)
	h.ok(h.env.Restore(api.ActionRequest{Action: api.ActionRestoreBackup, Run: res.Run}))
	if ps, _ := h.c.Placements(catalog.PlacementFilter{WorkspaceID: h.ws, State: "active"}); len(ps) != 0 {
		t.Fatalf("placements %+v", ps)
	}
	if ts, _ := h.c.Takeovers(h.ws); len(ts) != 0 {
		t.Fatalf("takeovers %+v", ts)
	}
}
