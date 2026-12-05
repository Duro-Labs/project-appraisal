package environment

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"appraisal/internal/api"
)

func shaOf(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

func TestMemoryFileOpRefusesAChangedTarget(t *testing.T) {
	f := newFixture(t)
	dir := filepath.Join(f.homes.Claude, "projects", "-fixture-app", "memory")
	os.MkdirAll(dir, 0o755)
	file := filepath.Join(dir, "deploy-notes.md")
	os.WriteFile(file, []byte("v1\n"), 0o644)
	f.env.opHook = func(i int, o op) error { return os.WriteFile(file, []byte("v2 from a session\n"), 0o644) }
	pl := &plan{action: "test", ops: []op{{Kind: "memory_file", Path: file, Content: []byte("catalog\n"), Mode: 0o644, SHA: shaOf([]byte("v1\n"))}}}
	if _, err := f.env.apply(pl, api.ActionRequest{}, api.ActionResult{}); err == nil || !strings.Contains(err.Error(), "changed since planning") {
		t.Fatalf("apply: %v", err)
	}
	if body, _ := os.ReadFile(file); string(body) != "v2 from a session\n" {
		t.Fatalf("file %q", body)
	}
}

func TestMemoryFileOpCreatesOnlyWhenAbsent(t *testing.T) {
	f := newFixture(t)
	dir := filepath.Join(f.homes.Claude, "projects", "-fixture-app", "memory")
	os.MkdirAll(dir, 0o755)
	file := filepath.Join(dir, "deploy-notes.md")
	f.env.opHook = func(i int, o op) error { return os.WriteFile(file, []byte("appeared\n"), 0o644) }
	pl := &plan{action: "test", ops: []op{{Kind: "memory_index", Path: file, Content: []byte("catalog\n"), Mode: 0o644}}}
	if _, err := f.env.apply(pl, api.ActionRequest{}, api.ActionResult{}); err == nil {
		t.Fatal("wrote over a file that appeared after planning")
	}
	if body, _ := os.ReadFile(file); string(body) != "appeared\n" {
		t.Fatalf("file %q", body)
	}
}

func TestClaimRecheckFailsTheRun(t *testing.T) {
	f := newFixture(t)
	file := filepath.Join(t.TempDir(), "deploy-notes.md")
	os.WriteFile(file, []byte("v2\n"), 0o644)
	committed := false
	pl := &plan{action: "test", ops: []op{{Kind: "claim_memory", Path: file, SHA: shaOf([]byte("v1\n"))}}, commit: func() error { committed = true; return nil }}
	if _, err := f.env.apply(pl, api.ActionRequest{}, api.ActionResult{}); err == nil || committed {
		t.Fatalf("stale claim applied: %v committed=%v", err, committed)
	}
	pl.ops[0].SHA = shaOf([]byte("v2\n"))
	if _, err := f.env.apply(pl, api.ActionRequest{}, api.ActionResult{}); err != nil || !committed {
		t.Fatalf("current claim: %v committed=%v", err, committed)
	}
}

func TestDigestStableAndExpectEnforced(t *testing.T) {
	f := newFixture(t)
	ref := f.skill("release-notes", releaseNotesFiles()...)
	req := api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID, DryRun: true}
	a := f.ok(f.env.Activate(req))
	b := f.ok(f.env.Activate(req))
	if a.Digest == "" || a.Digest != b.Digest {
		t.Fatalf("digests %q %q", a.Digest, b.Digest)
	}
	target := filepath.Join(f.homes.Claude, "skills", "release-notes")
	os.MkdirAll(target, 0o755)
	os.WriteFile(filepath.Join(target, "SKILL.md"), []byte("# placed by hand\n"), 0o644)
	runs, _ := f.env.BackupRuns()
	req.DryRun, req.Expect = false, a.Digest
	res, err := f.env.Activate(req)
	if err != nil || !strings.Contains(res.Refused, "the plan changed since the dry run") {
		t.Fatalf("stale confirm: %+v %v", res, err)
	}
	if body, _ := os.ReadFile(filepath.Join(target, "SKILL.md")); string(body) != "# placed by hand\n" {
		t.Fatalf("written: %q", body)
	}
	if after, _ := f.env.BackupRuns(); len(after) != len(runs) {
		t.Fatalf("backup runs %d → %d", len(runs), len(after))
	}
	fresh := f.ok(f.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID, DryRun: true}))
	req.Expect = fresh.Digest
	f.ok(f.env.Activate(req))
}
