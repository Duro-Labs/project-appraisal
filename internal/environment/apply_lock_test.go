package environment

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"appraisal/internal/api"
)

func holdActionsLock(t *testing.T, f *fixture) func() {
	t.Helper()
	path := filepath.Join(filepath.Dir(f.env.Backups.Root), "actions.lock")
	fh, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(fh.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	return func() { syscall.Flock(int(fh.Fd()), syscall.LOCK_UN); fh.Close() }
}

func TestApplyRefusesWhileAnotherProcessHoldsTheLock(t *testing.T) {
	f := newFixture(t)
	ref := f.skill("release-notes", releaseNotesFiles()...)
	f.env.lockWait = 1
	release := holdActionsLock(t, f)
	req := api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID, Tools: []string{"Claude"}}
	res, err := f.env.Activate(req)
	if err != nil || !strings.Contains(res.Refused, "another appraisal action is running") {
		t.Fatalf("held lock: %+v %v", res, err)
	}
	if _, err := os.Stat(filepath.Join(f.homes.Claude, "skills", "release-notes")); err == nil {
		t.Fatal("wrote while the lock was held")
	}
	dry := req
	dry.DryRun = true
	f.ok(f.env.Activate(dry))
	release()
	f.ok(f.env.Activate(req))
}

func TestRestoreRefusesWhileAnotherProcessHoldsTheLock(t *testing.T) {
	f := newFixture(t)
	ref := f.skill("release-notes", releaseNotesFiles()...)
	res := f.ok(f.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID, Tools: []string{"Claude"}}))
	f.env.lockWait = 1
	release := holdActionsLock(t, f)
	defer release()
	got, err := f.env.Restore(api.ActionRequest{Action: api.ActionRestoreBackup, Run: res.Run})
	if err != nil || !strings.Contains(got.Refused, "another appraisal action is running") {
		t.Fatalf("restore under lock: %+v %v", got, err)
	}
}
