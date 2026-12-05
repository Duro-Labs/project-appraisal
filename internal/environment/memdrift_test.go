package environment

import (
	"os"
	"strings"
	"testing"

	"appraisal/internal/api"
	"appraisal/internal/catalog"
)

func (h *memHome) placed(item int64) (catalog.Placement, []api.DriftFile) {
	h.t.Helper()
	p, err := h.c.Placement(item, h.ws)
	if err != nil {
		h.t.Fatal(err)
	}
	drift, err := h.env.Drift(p.ID)
	if err != nil {
		h.t.Fatal(err)
	}
	return p, drift
}

func (h *memHome) req(action string, item int64) api.ActionRequest {
	return api.ActionRequest{Action: action, ItemID: item, WorkspaceID: h.ws}
}

func memStatuses(drift []api.DriftFile) string {
	var out []string
	for _, d := range drift {
		out = append(out, d.Status)
	}
	return strings.Join(out, ",")
}

func TestNonOwnedFilesNeverDrift(t *testing.T) {
	h := newMemHome(t)
	ref := h.memory("deploy-notes.md", deployNotes)
	h.add(ref.ItemID, false)
	h.write("new.md", "written by a session\n")
	os.WriteFile(h.index, []byte(deployLine+"\n- [New](new.md) — a session's line\nprose\n"), 0o644)
	if _, drift := h.placed(ref.ItemID); len(drift) != 0 {
		t.Fatalf("drift %+v", drift)
	}
}

func TestRewordedLineIsDriftAndAdoptKeepsText(t *testing.T) {
	h := newMemHome(t)
	ref := h.memory("deploy-notes.md", deployNotes)
	h.add(ref.ItemID, false)
	reworded := "- [Deploys](deploy-notes.md) — reworded"
	os.WriteFile(h.index, []byte("top\n"+reworded+"\n"), 0o644)
	_, drift := h.placed(ref.ItemID)
	if memStatuses(drift) != "reworded" || drift[0].Path != h.index || !strings.Contains(drift[0].Detail, reworded) {
		t.Fatalf("drift %+v", drift)
	}
	before := tree(t, h.dir)
	h.ok(h.env.AdoptDrift(h.req(api.ActionAdoptDrift, ref.ItemID)))
	sameTree(t, "adopt writes nothing", before, tree(t, h.dir))
	p, drift := h.placed(ref.ItemID)
	lines, _ := h.c.MemoryLines(p.ID)
	if len(drift) != 0 || lines[0].Line != reworded || lines[0].After != "top" {
		t.Fatalf("after adopt %+v %+v", drift, lines)
	}
}

func TestRevertRewordedAndMissingLine(t *testing.T) {
	h := newMemHome(t)
	ref := h.memory("deploy-notes.md", deployNotes)
	h.add(ref.ItemID, false)
	os.WriteFile(h.index, []byte("- [Deploys](deploy-notes.md) — reworded\nkeep\n"), 0o644)
	h.ok(h.env.RevertDrift(h.req(api.ActionRevertDrift, ref.ItemID)))
	if got := h.read("MEMORY.md"); got != deployLine+"\nkeep\n" {
		t.Fatalf("revert reworded %q", got)
	}
	os.WriteFile(h.index, []byte("keep\n"), 0o644)
	if _, drift := h.placed(ref.ItemID); memStatuses(drift) != "missing" {
		t.Fatalf("drift %+v", drift)
	}
	h.ok(h.env.RevertDrift(h.req(api.ActionRevertDrift, ref.ItemID)))
	if got := h.read("MEMORY.md"); got != "keep\n"+deployLine+"\n" {
		t.Fatalf("revert missing %q", got)
	}
}

func TestChangedFileAdoptSavesVersion(t *testing.T) {
	h := newMemHome(t)
	ref := h.memory("deploy-notes.md", deployNotes)
	h.add(ref.ItemID, false)
	edited := deployNotes + "A session added this.\n"
	h.write("deploy-notes.md", edited)
	if _, drift := h.placed(ref.ItemID); memStatuses(drift) != "changed" {
		t.Fatalf("drift %+v", drift)
	}
	h.ok(h.env.AdoptDrift(h.req(api.ActionAdoptDrift, ref.ItemID)))
	p, drift := h.placed(ref.ItemID)
	files, _ := h.c.VersionFiles(p.VersionID)
	if len(drift) != 0 || p.VersionID == ref.VersionID || string(files[0].Content) != edited {
		t.Fatalf("after adopt %+v version %d %q", drift, p.VersionID, files[0].Content)
	}
	h.remove(ref.ItemID, false)
}

func TestMissingFileAdoptDeactivates(t *testing.T) {
	h := newMemHome(t)
	ref := h.memory("deploy-notes.md", deployNotes)
	h.add(ref.ItemID, false)
	os.Remove(h.dir + "/deploy-notes.md")
	if _, drift := h.placed(ref.ItemID); memStatuses(drift) != "missing" {
		t.Fatalf("drift %+v", drift)
	}
	h.ok(h.env.AdoptDrift(h.req(api.ActionAdoptDrift, ref.ItemID)))
	p, _ := h.c.Placement(ref.ItemID, h.ws)
	lines, _ := h.c.MemoryLines(p.ID)
	if p.State != "inactive" || lines[0].Active {
		t.Fatalf("placement %+v lines %+v", p, lines)
	}
	if got := h.read("MEMORY.md"); got != deployLine+"\n" {
		t.Fatalf("adopt wrote the index: %q", got)
	}
}

func TestRevertMissingFile(t *testing.T) {
	h := newMemHome(t)
	ref := h.memory("deploy-notes.md", deployNotes)
	h.add(ref.ItemID, false)
	h.write("deploy-notes.md", "changed\n")
	h.ok(h.env.RevertDrift(h.req(api.ActionRevertDrift, ref.ItemID)))
	if got := h.read("deploy-notes.md"); got != deployNotes {
		t.Fatalf("revert changed %q", got)
	}
	os.Remove(h.dir + "/deploy-notes.md")
	h.ok(h.env.RevertDrift(h.req(api.ActionRevertDrift, ref.ItemID)))
	if got := h.read("deploy-notes.md"); got != deployNotes {
		t.Fatalf("revert missing %q", got)
	}
}

func TestChooseVersionRewritesFile(t *testing.T) {
	h := newMemHome(t)
	v1 := h.memory("deploy-notes.md", deployNotes)
	v2 := h.memory("deploy-notes.md", deployNotes+"Second version.\n")
	h.ok(h.env.Activate(api.ActionRequest{Action: api.ActionAddToProject, ItemID: v1.ItemID, WorkspaceID: h.ws, VersionID: v1.VersionID}))
	req := h.req(api.ActionChooseVersion, v1.ItemID)
	req.VersionID = v2.VersionID
	h.ok(h.env.ChooseVersion(req))
	if got := h.read("deploy-notes.md"); got != deployNotes+"Second version.\n" {
		t.Fatalf("file %q", got)
	}
	if got := h.read("MEMORY.md"); got != deployLine+"\n" {
		t.Fatalf("index changed: %q", got)
	}
	if _, drift := h.placed(v1.ItemID); len(drift) != 0 {
		t.Fatalf("drift %+v", drift)
	}
}

func TestDuplicatedLineRefusesAdoptAndRevert(t *testing.T) {
	h := newMemHome(t)
	ref := h.memory("deploy-notes.md", deployNotes)
	h.add(ref.ItemID, false)
	os.WriteFile(h.index, []byte(deployLine+"\n- [again](deploy-notes.md)\n"), 0o644)
	if _, drift := h.placed(ref.ItemID); memStatuses(drift) != "duplicated" {
		t.Fatalf("drift %+v", drift)
	}
	for _, do := range []func(api.ActionRequest) (api.ActionResult, error){h.env.AdoptDrift, h.env.RevertDrift} {
		res, err := do(h.req(api.ActionAdoptDrift, ref.ItemID))
		if err != nil || !strings.Contains(res.Refused, "by hand") {
			t.Fatalf("%+v %v", res, err)
		}
	}
}
