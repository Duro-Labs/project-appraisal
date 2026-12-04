package environment

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"appraisal/internal/api"
	"appraisal/internal/catalog"
	"appraisal/internal/ingest"
	"github.com/Duro-Labs/project-appraisal/agent-inventory/scan"
)

func TestDoRoutesAndRejectsUnknownActions(t *testing.T) {
	f := newFixture(t)
	ref := f.skill("release-notes", releaseNotesFiles()...)
	if _, err := f.env.Do(api.ActionRequest{Action: "explode"}); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("unknown action: %v", err)
	}
	if _, err := f.env.Do(api.ActionRequest{Action: api.ActionDeactivate, ItemID: ref.ItemID, WorkspaceID: f.global}); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("deactivate without placement: %v", err)
	}
	res := f.ok(f.env.Do(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID, Tools: []string{"Claude"}}))
	if res.Action != api.ActionMakeGlobal || res.Run == "" {
		t.Fatalf("result %+v", res)
	}
}

func TestRestoreUndoesAnActionWithItsPlacement(t *testing.T) {
	f := newFixture(t)
	ref := f.skill("release-notes", releaseNotesFiles()...)
	before := tree(t, f.home)
	res := f.ok(f.env.Do(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID}))
	dry := f.ok(f.env.Do(api.ActionRequest{Action: api.ActionRestoreBackup, Run: res.Run, DryRun: true}))
	if len(dry.Changes) == 0 || dry.Changes[0].Op != "restore" {
		t.Fatalf("restore dry run %+v", dry)
	}
	undo := f.ok(f.env.Do(api.ActionRequest{Action: api.ActionRestoreBackup, Run: res.Run}))
	sameTree(t, "after restore", before, tree(t, f.home))
	if _, err := f.c.Placement(ref.ItemID, f.global); !errors.Is(err, catalog.ErrNotFound) {
		t.Fatalf("placement survived restore: %v", err)
	}
	runs, _ := f.env.BackupRuns()
	if len(runs) != 2 || runs[0].Run != undo.Run || runs[1].RestoredBy != undo.Run {
		t.Fatalf("runs %+v", runs)
	}
	f.ok(f.env.Do(api.ActionRequest{Action: api.ActionRestoreBackup, Run: undo.Run}))
	if _, err := os.Stat(filepath.Join(f.homes.Claude, "skills", "release-notes", "SKILL.md")); err != nil {
		t.Fatal("restoring the restore did not bring the skill back")
	}
	if _, err := f.env.Do(api.ActionRequest{Action: api.ActionRestoreBackup, Run: "no-such-run"}); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("unknown run: %v", err)
	}
}

func TestRestoreDryRunRefusesAfterLaterChanges(t *testing.T) {
	f := newFixture(t)
	ref := f.skill("release-notes", releaseNotesFiles()...)
	first := f.ok(f.env.Do(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID, Tools: []string{"Claude"}}))
	skillMD := filepath.Join(f.homes.Claude, "skills", "release-notes", "SKILL.md")
	os.WriteFile(skillMD, []byte("# edited after the run\n"), 0o644)
	dry, err := f.env.Do(api.ActionRequest{Action: api.ActionRestoreBackup, Run: first.Run, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(dry.Refused, skillMD) || !strings.Contains(dry.Refused, "changed after this backup") {
		t.Fatalf("path conflict: %+v", dry)
	}
	os.WriteFile(skillMD, releaseNotesFiles()[0].Content, 0o644)
	p, err := f.c.Placement(ref.ItemID, f.global)
	if err != nil {
		t.Fatal(err)
	}
	rows, _ := f.c.Projections(p.ID)
	excludes, _ := f.c.Excludes(p.ID)
	p.Tools = []string{"Claude", "Cursor"}
	if _, err := f.c.SavePlacement(catalog.PlacementChange{Placement: p, Projections: rows, Excludes: excludes}); err != nil {
		t.Fatal(err)
	}
	dry, err = f.env.Do(api.ActionRequest{Action: api.ActionRestoreBackup, Run: first.Run, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(dry.Refused, "catalog rows changed after this backup") {
		t.Fatalf("catalog conflict: %+v", dry)
	}
}

func TestWorkspaceItemsShowPlacementStates(t *testing.T) {
	f := newFixture(t)
	ref := f.skill("release-notes", releaseNotesFiles()...)
	state := func() api.WorkspaceItem {
		rows, err := f.env.WorkspaceItems(f.global)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			if row.ItemID == ref.ItemID {
				return row
			}
		}
		return api.WorkspaceItem{}
	}
	f.ok(f.env.Do(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID, Tools: []string{"Claude"}}))
	root := filepath.Join(f.homes.Claude, "skills", "release-notes")
	if row := state(); row.State != "active" || row.PlacementID == 0 || len(row.Paths) != 1 || row.Paths[0] != root {
		t.Fatalf("active row %+v", row)
	}
	os.WriteFile(filepath.Join(root, "SKILL.md"), []byte("# edited\n"), 0o644)
	if row := state(); row.State != "drift" {
		t.Fatalf("drift row %+v", row)
	}
	f.ok(f.env.Do(api.ActionRequest{Action: api.ActionRevertDrift, ItemID: ref.ItemID, WorkspaceID: f.global}))
	f.ok(f.env.Do(api.ActionRequest{Action: api.ActionDeactivate, ItemID: ref.ItemID, WorkspaceID: f.global}))
	if row := state(); row.State != "inactive" {
		t.Fatalf("inactive row %+v", row)
	}
	detail, err := f.env.Item(ref.ItemID)
	if err != nil || len(detail.Placements) != 1 || detail.Placements[0].Workspace != "Global" || detail.Placements[0].State != "inactive" {
		t.Fatalf("item placements %+v, %v", detail.Placements, err)
	}
	workspaces, _ := f.env.Workspaces()
	if workspaces[0].Counts["skill"] != 1 {
		t.Fatalf("counts %+v", workspaces[0].Counts)
	}
}

func TestWorkspaceItemsDropsDeletedScanFinding(t *testing.T) {
	f := newFixture(t)
	root := filepath.Join(f.homes.Claude, "skills", "lint-rules")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "SKILL.md"), []byte("# Lint rules\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ingest.Scan(f.c, ingest.LocalConfig{Scan: scan.Config{ClaudeHome: f.homes.Claude, CodexHome: f.homes.Codex, CursorHome: f.homes.Cursor, SharedHome: f.homes.Agents}, Host: "h"}); err != nil {
		t.Fatal(err)
	}
	find := func() bool {
		rows, err := f.env.WorkspaceItems(f.global)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			if row.Name == "lint-rules" && row.State == "unmanaged" {
				return true
			}
		}
		return false
	}
	if !find() {
		t.Fatal("scan finding missing")
	}
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	if find() {
		t.Fatal("deleted scan finding still shown")
	}
}

func TestRestoreRefusesRunsThatCannotBeRestored(t *testing.T) {
	cases := []struct {
		name, want string
		setup      func(f *fixture, item int64) string
	}{
		{"aborted", "was aborted", func(f *fixture, item int64) string {
			f.env.opHook = func(i int, o op) error {
				if i == 2 {
					return errors.New("disk full")
				}
				return nil
			}
			if _, err := f.env.Do(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: item}); err == nil {
				t.Fatal("hook error swallowed")
			}
			f.env.opHook = nil
			runs, _ := f.env.Backups.List()
			return runs[0].ID
		}},
		{"unfinished", "did not finish", func(f *fixture, item int64) string {
			run, err := f.env.Backups.Begin(api.ActionMakeGlobal, api.ActionRequest{}, catalog.Snapshot{})
			if err != nil {
				t.Fatal(err)
			}
			if err := run.Keep(filepath.Join(f.homes.Claude, "skills", "release-notes")); err != nil {
				t.Fatal(err)
			}
			return run.ID
		}},
		{"already restored", "already restored by", func(f *fixture, item int64) string {
			res := f.ok(f.env.Do(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: item}))
			f.ok(f.env.Do(api.ActionRequest{Action: api.ActionRestoreBackup, Run: res.Run}))
			return res.Run
		}},
		{"stuck restore claim", "being restored", func(f *fixture, item int64) string {
			res := f.ok(f.env.Do(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: item}))
			if _, err := f.c.DB().Exec(`UPDATE catalog_backup_runs SET restored_by='restoring:x' WHERE run=?`, res.Run); err != nil {
				t.Fatal(err)
			}
			return res.Run
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			ref := f.skill("release-notes", releaseNotesFiles()...)
			run := tc.setup(f, ref.ItemID)
			before := tree(t, f.home)
			runsBefore, _ := f.env.Backups.List()
			for _, dry := range []bool{true, false} {
				res, err := f.env.Do(api.ActionRequest{Action: api.ActionRestoreBackup, Run: run, DryRun: dry})
				if err != nil {
					t.Fatalf("DryRun=%v: %v", dry, err)
				}
				if !strings.Contains(res.Refused, tc.want) || res.Run != "" {
					t.Fatalf("DryRun=%v: %+v", dry, res)
				}
			}
			sameTree(t, "after refused restore", before, tree(t, f.home))
			if runs, _ := f.env.Backups.List(); len(runs) != len(runsBefore) {
				t.Fatalf("refused restore made a run: %d → %d", len(runsBefore), len(runs))
			}
		})
	}
}

func TestDoRoutesSourceActions(t *testing.T) {
	f := newFixture(t)
	for _, action := range []string{api.ActionSetSource, api.ActionFollowSource, api.ActionUpdateFromSource} {
		if _, err := f.env.Do(api.ActionRequest{Action: action}); err != nil && strings.Contains(err.Error(), "unknown action") {
			t.Fatalf("%s not routed: %v", action, err)
		}
	}
}
