package environment

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"appraisal/internal/api"
	"appraisal/internal/catalog"
	"appraisal/internal/locations"
)

func TestProbeFindsWhichToolsReadWhichFolders(t *testing.T) {
	f := newFixture(t)
	ws := filepath.Join(t.TempDir(), "probe")
	os.MkdirAll(ws, 0o755)
	git(t, ws, "init", "-q")
	before := tree(t, f.home)
	called := map[string]bool{}
	cfg := ProbeConfig{Candidates: DefaultCandidates(), Runners: DefaultRunners, Workspace: ws,
		Exec: func(dir string, argv []string) ([]byte, error) {
			called[argv[0]] = true
			if dir != ws {
				t.Fatalf("session started in %s", dir)
			}
			if _, err := os.Stat(filepath.Join(f.homes.Claude, "skills", "appraisal-probe-claude", "SKILL.md")); err != nil {
				t.Fatal("sessions started before the probe skills were written")
			}
			return map[string][]byte{
				"claude": []byte("appraisal-probe-claude\nappraisal-probe-p-claude\n"),
				"codex":  []byte("- `appraisal-probe-codex`\n- appraisal-probe-p-agents\n"),
			}[argv[0]], nil
		}}

	dry, _, err := f.env.ProbeStart(cfg, api.ActionRequest{DryRun: true})
	if err != nil || len(called) != 0 || len(dry.Commands) != 2 || !strings.HasPrefix(dry.Commands[0], "claude -p") {
		t.Fatalf("dry run %+v, called %v, err %v", dry, called, err)
	}
	sameTree(t, "dry run", before, tree(t, f.home))

	res, state, err := f.env.ProbeStart(cfg, api.ActionRequest{})
	if err != nil || !called["claude"] || !called["codex"] || state.Run != res.Run {
		t.Fatalf("start %+v %+v %v", res, state, err)
	}
	if !strings.Contains(strings.Join(res.Warnings, "\n"), "probe-finish "+res.Run) {
		t.Fatalf("Cursor step missing: %v", res.Warnings)
	}
	if _, err := f.env.ProbeFinish(res.Run, nil, "2026-12-04"); err == nil {
		t.Fatal("finished without a Cursor answer")
	}
	table, err := f.env.ProbeFinish(res.Run, []byte("appraisal-probe-claude\nappraisal-probe-codex\nappraisal-probe-cursor\nappraisal-probe-p-claude\nappraisal-probe-p-cursor\n"), "2026-12-04")
	if err != nil {
		t.Fatal(err)
	}
	sameTree(t, "after finish", before, tree(t, f.home))
	got := map[string][]string{}
	for _, l := range table.Locations {
		got[l.ID] = l.Tools
		if !l.Confirmed {
			t.Fatalf("%s not confirmed", l.ID)
		}
	}
	want := map[string][]string{"claude": {"Claude", "Cursor"}, "codex": {"Codex", "Cursor"}, "cursor": {"Cursor"}, "p-claude": {"Claude", "Cursor"}, "p-agents": {"Codex"}, "p-cursor": {"Cursor"}}
	if len(got) != len(want) {
		t.Fatalf("locations %v", got)
	}
	for id, tools := range want {
		if !slices.Equal(got[id], tools) {
			t.Fatalf("%s: %v, want %v", id, got[id], tools)
		}
	}
	encoded, _ := json.Marshal(table)
	if _, err := locations.Parse(encoded); err != nil {
		t.Fatalf("table does not parse: %v", err)
	}
	if _, err := f.env.ProbeFinish(res.Run, []byte("appraisal-probe-claude\n"), "2026-12-05"); err == nil {
		t.Fatal("finished the same probe twice")
	}
}

func TestProbeNamesStripsListMarkup(t *testing.T) {
	got := ProbeNames([]byte("- `a`\n* b\n1. c\n\n  d  \n"))
	if !slices.Equal(got, []string{"a", "b", "c", "d"}) {
		t.Fatalf("%v", got)
	}
}

func TestProbeRunnerErrorRestoresCanaries(t *testing.T) {
	f := newFixture(t)
	ws := t.TempDir()
	before := tree(t, f.home)
	cfg := ProbeConfig{Candidates: DefaultCandidates(), Runners: DefaultRunners[:1], Workspace: ws,
		Exec: func(string, []string) ([]byte, error) { return nil, os.ErrPermission }}
	if _, _, err := f.env.ProbeStart(cfg, api.ActionRequest{}); err == nil {
		t.Fatal("runner error swallowed")
	}
	sameTree(t, "after failed probe", before, tree(t, f.home))
	if _, err := os.Stat(filepath.Join(ws, ".claude")); err == nil {
		t.Fatal("project canary folders left behind")
	}
}

func TestLoadedSkillsFlagsInactiveCatalogSkills(t *testing.T) {
	f := newFixture(t)
	active := f.skill("release-notes", releaseNotesFiles()...)
	f.skill("lint-rules", releaseNotesFiles()[0])
	f.ok(f.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: active.ItemID, Tools: []string{"Claude"}}))
	cfg := ProbeConfig{Runners: DefaultRunners[:1], Workspace: t.TempDir(),
		Exec: func(dir string, argv []string) ([]byte, error) {
			return []byte("release-notes\nlint-rules\nbuilt-in-helper\n"), nil
		}}
	reports, err := f.env.LoadedSkills(cfg, []byte("lint-rules\n"))
	if err != nil || len(reports) != 2 {
		t.Fatalf("%+v, %v", reports, err)
	}
	if !slices.Equal(reports[0].Unexpected, []string{"lint-rules"}) || reports[1].Tool != "Cursor" || !slices.Equal(reports[1].Unexpected, []string{"lint-rules"}) {
		t.Fatalf("%+v", reports)
	}
}

func TestLoadedSkillsReleasesLockWhileRunnerWaits(t *testing.T) {
	f := newFixture(t)
	started := make(chan struct{})
	release := make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	workspace := t.TempDir()
	done := make(chan error, 1)
	go func() {
		_, err := f.env.LoadedSkills(ProbeConfig{Workspace: workspace, Runners: DefaultRunners[:1], Exec: func(string, []string) ([]byte, error) {
			close(started)
			<-release
			return nil, nil
		}}, nil)
		done <- err
	}()
	<-started
	read := make(chan error, 1)
	go func() {
		_, err := f.env.Restore(api.ActionRequest{Action: api.ActionRestoreBackup, DryRun: true})
		read <- err
	}()
	select {
	case err := <-read:
		if err == nil {
			t.Fatal("read accepted an empty run")
		}
	case <-time.After(time.Second):
		t.Fatal("Env read waited for the runner")
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestLoadedSkillsIgnoresProjectItemsSharingAnActiveGlobalName(t *testing.T) {
	f := newFixture(t)
	global := f.skill("release-notes", releaseNotesFiles()...)
	f.ok(f.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: global.ItemID, Tools: []string{"Claude"}}))
	if _, err := f.c.PutVersion(catalog.NewVersion{Key: "repo:example-app:skills/release-notes/SKILL.md", Kind: "skill", Name: "release-notes",
		Tools: locations.Tools, Files: releaseNotesFiles(), Origin: catalog.Origin{SourceID: f.src, Path: "/work/example-app/release-notes"}}); err != nil {
		t.Fatal(err)
	}
	cfg := ProbeConfig{Runners: DefaultRunners[:1], Workspace: t.TempDir(),
		Exec: func(string, []string) ([]byte, error) { return []byte("release-notes\n"), nil }}
	reports, err := f.env.LoadedSkills(cfg, nil)
	if err != nil || len(reports) != 1 || len(reports[0].Unexpected) != 0 {
		t.Fatalf("%+v, %v", reports, err)
	}
}

func TestLoadedSkillsIgnoresToolShippedSkills(t *testing.T) {
	f := newFixture(t)
	f.skill("lint-rules", releaseNotesFiles()[0])
	f.skill("release-notes", releaseNotesFiles()...)
	writeSkill(t, filepath.Join(f.homes.Claude, "skills", "synced", "lint-rules"), "# Shipped by the tool\n")
	f.scan()
	cfg := ProbeConfig{Runners: DefaultRunners[:1], Workspace: t.TempDir(),
		Exec: func(string, []string) ([]byte, error) { return []byte("lint-rules\nrelease-notes\n"), nil }}
	reports, err := f.env.LoadedSkills(cfg, nil)
	if err != nil || len(reports) != 1 || !slices.Equal(reports[0].Unexpected, []string{"release-notes"}) {
		t.Fatalf("%+v, %v", reports, err)
	}
}

func TestProbeSkipsLinkedFolders(t *testing.T) {
	f := newFixture(t)
	ws := t.TempDir()
	target := t.TempDir()
	skills := filepath.Join(f.homes.Claude, "skills")
	os.Remove(skills)
	if err := os.Symlink(target, skills); err != nil {
		t.Fatal(err)
	}
	cfg := ProbeConfig{Candidates: DefaultCandidates(), Runners: DefaultRunners[:1], Workspace: ws,
		Exec: func(string, []string) ([]byte, error) { return []byte("appraisal-probe-codex\n"), nil }}
	res, state, err := f.env.ProbeStart(cfg, api.ActionRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(target); len(entries) != 0 {
		t.Fatalf("canary written through the link: %v", entries)
	}
	if !strings.Contains(strings.Join(res.Warnings, "\n"), skills+" linked to") {
		t.Fatalf("no link warning: %v", res.Warnings)
	}
	for _, c := range state.Candidates {
		if c.ID == "claude" {
			t.Fatal("linked candidate probed")
		}
	}
	if _, err := os.Stat(filepath.Join(f.homes.Codex, "skills", "appraisal-probe-codex", "SKILL.md")); err != nil {
		t.Fatal("other candidates not probed")
	}
}

func TestProbeRestoreFailureNamesRunAndCanaries(t *testing.T) {
	f := newFixture(t)
	ws := t.TempDir()
	stray := filepath.Join(ws, ".claude", "stray.txt")
	cfg := ProbeConfig{Candidates: DefaultCandidates(), Runners: DefaultRunners[:1], Workspace: ws,
		Exec: func(string, []string) ([]byte, error) {
			os.WriteFile(stray, []byte("x"), 0o644)
			return nil, os.ErrPermission
		}}
	_, _, err := f.env.ProbeStart(cfg, api.ActionRequest{})
	if err == nil {
		t.Fatal("runner error swallowed")
	}
	runs, _ := f.env.Backups.List()
	if len(runs) != 1 || !strings.Contains(err.Error(), runs[0].ID) || !strings.Contains(err.Error(), filepath.Join(ws, ".claude", "skills", "appraisal-probe-p-claude", "SKILL.md")) {
		t.Fatalf("error does not name the run and canaries: %v", err)
	}
}

func TestProbeLeavesALinkedCanaryFolderAlone(t *testing.T) {
	f := newFixture(t)
	outside, precious := outsideWithPrecious(t, "SKILL.md")
	canary := filepath.Join(f.homes.Claude, "skills", ProbePrefix+"claude")
	if err := os.Symlink(outside, canary); err != nil {
		t.Fatal(err)
	}
	cfg := ProbeConfig{Candidates: DefaultCandidates(), Runners: DefaultRunners[:1], Workspace: t.TempDir(),
		Exec: func(string, []string) ([]byte, error) { return []byte("appraisal-probe-codex\n"), nil }}
	res, state, err := f.env.ProbeStart(cfg, api.ActionRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(precious); err != nil {
		t.Fatalf("probe deleted through the link: %v", err)
	}
	if !strings.Contains(strings.Join(res.Warnings, "\n"), canary+" linked to") {
		t.Fatalf("no link warning: %v", res.Warnings)
	}
	for _, c := range state.Candidates {
		if c.ID == "claude" {
			t.Fatal("linked canary folder probed")
		}
	}
}
