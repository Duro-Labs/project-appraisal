package environment

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"appraisal/internal/api"
	"appraisal/internal/catalog"
	"appraisal/internal/envfs"
	"appraisal/internal/locations"
)

func TestActivateDeactivateActivateIsByteAndModeIdentical(t *testing.T) {
	f := newFixture(t)
	ref := f.skill("release-notes", releaseNotesFiles()...)
	before := tree(t, f.home)
	f.ok(f.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID, Tools: []string{"Claude", "Cursor"}}))
	active := tree(t, f.home)
	root := filepath.Join(".claude", "skills", "release-notes")
	for rel, want := range map[string]string{
		filepath.Join(root, "scripts", "collect.sh"): ":755",
		filepath.Join(root, "notes", "private.txt"):  ":600",
		filepath.Join(root, "SKILL.md"):              ":644",
		filepath.Join(root, "REFERENCE.md"):          "link:../shared/REFERENCE.md",
	} {
		if !strings.HasSuffix(active[rel], want) && active[rel] != want {
			t.Fatalf("%s = %q, want …%s", rel, active[rel], want)
		}
	}
	f.ok(f.env.Deactivate(api.ActionRequest{Action: api.ActionDeactivate, ItemID: ref.ItemID, WorkspaceID: f.global}))
	sameTree(t, "after deactivate", before, tree(t, f.home))
	if p, _ := f.c.Placement(ref.ItemID, f.global); p.State != "inactive" || len(p.Tools) != 2 {
		t.Fatalf("placement %+v", p)
	}
	f.ok(f.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID}))
	sameTree(t, "after reactivate", active, tree(t, f.home))
}

func TestSkillForClaudeAndCursorIsWrittenOnce(t *testing.T) {
	f := newFixture(t)
	ref := f.skill("release-notes", releaseNotesFiles()...)
	res := f.ok(f.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID, Tools: []string{"Claude", "Cursor"}}))
	if len(res.Warnings) != 0 {
		t.Fatalf("warnings %v", res.Warnings)
	}
	for dir, want := range map[string]bool{f.homes.Claude: true, f.homes.Codex: false, f.homes.Cursor: false, f.homes.Agents: false} {
		if _, err := os.Stat(filepath.Join(dir, "skills", "release-notes", "SKILL.md")); (err == nil) != want {
			t.Fatalf("%s: present=%v, want %v", dir, err == nil, want)
		}
	}
	other := f.skill("lint-rules", catalog.File{Path: "SKILL.md", Mode: 0o644, Content: []byte("# Lint rules\n")})
	res = f.ok(f.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: other.ItemID, Tools: []string{"Claude"}}))
	if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "also reaches Cursor") {
		t.Fatalf("warnings %v", res.Warnings)
	}
}

func TestProjectPlacementReachesEveryWorktreeAndIsExcluded(t *testing.T) {
	f := newFixture(t)
	repo, worktree := repoWithWorktree(t)
	exclude := filepath.Join(repo, ".git", "info", "exclude")
	original, _ := os.ReadFile(exclude)
	ws := f.project(repo, worktree)
	ref := f.skill("release-notes", releaseNotesFiles()...)
	f.ok(f.env.Activate(api.ActionRequest{Action: api.ActionAddToProject, ItemID: ref.ItemID, WorkspaceID: ws, Tools: []string{"Claude", "Codex"}}))
	for _, dir := range []string{repo, worktree} {
		for _, rel := range []string{".claude/skills/release-notes/SKILL.md", ".agents/skills/release-notes/SKILL.md"} {
			if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel))); err != nil {
				t.Fatalf("%s: %v", rel, err)
			}
		}
		if status := git(t, dir, "status", "--porcelain"); status != "" {
			t.Fatalf("%s not excluded:\n%s", dir, status)
		}
	}
	body, _ := os.ReadFile(exclude)
	want := string(original) + envfs.BlockStart + "\n/.agents/skills/release-notes/\n/.claude/skills/release-notes/\n" + envfs.BlockEnd + "\n"
	if string(body) != want {
		t.Fatalf("exclude:\n%s", body)
	}
	f.ok(f.env.Deactivate(api.ActionRequest{Action: api.ActionDeactivate, ItemID: ref.ItemID, WorkspaceID: ws}))
	if body, _ := os.ReadFile(exclude); string(body) != string(original) {
		t.Fatalf("exclude after deactivate:\n%s", body)
	}
	for _, dir := range []string{repo, worktree} {
		if _, err := os.Stat(filepath.Join(dir, ".claude")); !os.IsNotExist(err) {
			t.Fatalf("%s/.claude left behind: %v", dir, err)
		}
	}
	if _, err := f.env.Activate(api.ActionRequest{Action: api.ActionAddToProject, ItemID: ref.ItemID, WorkspaceID: f.global}); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("add_to_project on Global: %v", err)
	}
	if _, err := f.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID + 1000}); !errors.Is(err, catalog.ErrNotFound) {
		t.Fatalf("unknown item: %v", err)
	}
}

func TestDryRunChangesNothing(t *testing.T) {
	f := newFixture(t)
	ref := f.skill("release-notes", releaseNotesFiles()...)
	before := tree(t, f.home)
	res := f.ok(f.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID, DryRun: true}))
	sameTree(t, "dry run", before, tree(t, f.home))
	if _, err := f.c.Placement(ref.ItemID, f.global); !errors.Is(err, catalog.ErrNotFound) {
		t.Fatalf("dry run created a placement: %v", err)
	}
	if runs, _ := f.env.Backups.List(); len(runs) != 0 {
		t.Fatalf("dry run made a backup: %+v", runs)
	}
	skillMD := filepath.Join(f.homes.Claude, "skills", "release-notes", "SKILL.md")
	found := false
	for _, ch := range res.Changes {
		found = found || (ch.Op == "write" && ch.Path == skillMD)
	}
	if !found || res.Run != "" || !strings.HasPrefix(res.BackupDir, filepath.Join(f.env.Backups.Root, api.ActionMakeGlobal)) {
		t.Fatalf("dry run result %+v", res)
	}
}

func TestActivatingOverAnUnmanagedCopyReplacesItWithABackup(t *testing.T) {
	f := newFixture(t)
	skillMD := filepath.Join(f.homes.Claude, "skills", "release-notes", "SKILL.md")
	os.MkdirAll(filepath.Dir(skillMD), 0o755)
	os.WriteFile(skillMD, []byte("# hand-made copy\n"), 0o644)
	ref := f.skill("release-notes", releaseNotesFiles()...)
	res := f.ok(f.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID, Tools: []string{"Claude"}}))
	replaced := false
	for _, ch := range res.Changes {
		replaced = replaced || (ch.Op == "replace" && ch.Path == skillMD && ch.Detail == "unmanaged file")
	}
	if !replaced {
		t.Fatalf("changes %+v", res.Changes)
	}
	run, _ := f.env.Backups.Get(res.Run)
	kept := false
	for _, p := range run.Paths {
		kept = kept || (p.Path == skillMD && p.Before.Type == "file")
	}
	if !kept {
		t.Fatalf("backup %+v", run)
	}
}

func TestProjectionNeverWritesThroughALinkedSkillFolder(t *testing.T) {
	f := newFixture(t)
	elsewhere := filepath.Join(t.TempDir(), "other-repo", "release-notes")
	os.MkdirAll(elsewhere, 0o755)
	os.WriteFile(filepath.Join(elsewhere, "SKILL.md"), []byte("# kept in another repo\n"), 0o644)
	root := filepath.Join(f.homes.Claude, "skills", "release-notes")
	os.Symlink(elsewhere, root)
	target := tree(t, elsewhere)
	before := tree(t, f.home)
	ref := f.skill("release-notes", releaseNotesFiles()...)
	res, err := f.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID, Tools: []string{"Claude"}})
	if err != nil || !strings.Contains(res.Refused, "linked to "+elsewhere+": take over or unlink first") {
		t.Fatalf("refused %q, err %v", res.Refused, err)
	}
	sameTree(t, "home", before, tree(t, f.home))
	sameTree(t, "link target", target, tree(t, elsewhere))
	os.Remove(root)
	os.MkdirAll(root, 0o755)
	os.Symlink(filepath.Join(elsewhere, ".."), filepath.Join(root, "scripts"))
	if res, _ := f.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID, Tools: []string{"Claude"}}); !strings.Contains(res.Refused, "linked to") {
		t.Fatalf("linked subfolder: %q", res.Refused)
	}
	sameTree(t, "link target after subfolder case", target, tree(t, elsewhere))
}

func TestResultSlicesAreNeverNull(t *testing.T) {
	f := newFixture(t)
	ref := f.skill("release-notes", releaseNotesFiles()...)
	res := f.ok(f.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID, Tools: []string{"Claude", "Cursor"}, DryRun: true}))
	body, _ := json.Marshal(res)
	for _, want := range []string{`"Warnings":[]`, `"Commands":[]`} {
		if !strings.Contains(string(body), want) {
			t.Fatalf("%s lacks %s", body, want)
		}
	}
}

func TestProjectionRefusals(t *testing.T) {
	cases := map[string]func(f *fixture) (api.ActionRequest, string){
		"rule": func(f *fixture) (api.ActionRequest, string) {
			ref, _ := f.c.PutVersion(catalog.NewVersion{Key: "rule:CLAUDE.md", Kind: "rule", Name: "CLAUDE.md", Tools: []string{"Claude"}, Files: []catalog.File{{Path: "CLAUDE.md", Content: []byte("x")}}, Origin: catalog.Origin{SourceID: f.src, Path: "/x"}})
			return api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID}, "this is the file the catalog writes"
		},
		"tool": func(f *fixture) (api.ActionRequest, string) {
			ref := f.skill("release-notes", releaseNotesFiles()...)
			return api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID, Tools: []string{"Gemini"}}, "Gemini"
		},
		"absent": func(f *fixture) (api.ActionRequest, string) {
			ref := f.skill("big", catalog.File{Path: "SKILL.md", Absent: true, SHA: strings.Repeat("a", 64), Size: 3})
			return api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID}, "not stored"
		},
		"redacted": func(f *fixture) (api.ActionRequest, string) {
			ref := f.skill("secretive", catalog.File{Path: "SKILL.md", Mode: 0o644, Content: []byte("token=[REDACTED]\n"), Redacted: []string{"token"}})
			return api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID}, "redacted"
		},
		"name": func(f *fixture) (api.ActionRequest, string) {
			ref := f.skill(".hidden", catalog.File{Path: "SKILL.md", Mode: 0o644, Content: []byte("# h\n")})
			return api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID}, "name"
		},
		"set repo": func(f *fixture) (api.ActionRequest, string) {
			os.MkdirAll(filepath.Join(f.homes.Codex, "skills", ".git"), 0o755)
			ref := f.skill("release-notes", releaseNotesFiles()...)
			return api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID, Tools: []string{"Codex", "Cursor"}}, "dissolve the sets first"
		},
		"unconfirmed": func(f *fixture) (api.ActionRequest, string) {
			table := locations.Table{Locations: append([]locations.Location(nil), testTable.Locations...)}
			table.Locations[0].Confirmed = false
			f.env.Table = table
			ref := f.skill("release-notes", releaseNotesFiles()...)
			return api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID, Tools: []string{"Claude"}}, "not confirmed"
		},
		"tracked": func(f *fixture) (api.ActionRequest, string) {
			repo, _ := repoWithWorktree(f.t)
			skillMD := filepath.Join(repo, ".claude", "skills", "release-notes", "SKILL.md")
			os.MkdirAll(filepath.Dir(skillMD), 0o755)
			os.WriteFile(skillMD, []byte("# committed\n"), 0o644)
			git(f.t, repo, "add", ".claude")
			git(f.t, repo, "commit", "-qm", "skill")
			ws := f.project(repo)
			ref := f.skill("release-notes", releaseNotesFiles()...)
			return api.ActionRequest{Action: api.ActionAddToProject, ItemID: ref.ItemID, WorkspaceID: ws, Tools: []string{"Claude"}}, "tracked"
		},
		"owned": func(f *fixture) (api.ActionRequest, string) {
			first := f.skill("release-notes", releaseNotesFiles()...)
			f.ok(f.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: first.ItemID, Tools: []string{"Claude"}}))
			second, _ := f.c.PutVersion(catalog.NewVersion{Key: "repo:github.com/example-org/example-app:skills/release-notes", Kind: "skill", Name: "release-notes", Tools: locations.Tools,
				Files: []catalog.File{{Path: "SKILL.md", Mode: 0o644, Content: []byte("# other\n")}}, Origin: catalog.Origin{SourceID: f.src, Path: "/y"}})
			return api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: second.ItemID, Tools: []string{"Claude"}}, "already projected"
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			req, want := setup(f)
			before := tree(t, f.home)
			placementsBefore, _ := f.c.Placements(catalog.PlacementFilter{})
			res, err := f.env.Activate(req)
			if err != nil || !strings.Contains(res.Refused, want) {
				t.Fatalf("refused %q, err %v; want %q", res.Refused, err, want)
			}
			sameTree(t, name, before, tree(t, f.home))
			if after, _ := f.c.Placements(catalog.PlacementFilter{}); len(after) != len(placementsBefore) {
				t.Fatalf("placements %d → %d", len(placementsBefore), len(after))
			}
		})
	}
}

func TestFailedApplyRestoresEverything(t *testing.T) {
	f := newFixture(t)
	ref := f.skill("release-notes", releaseNotesFiles()...)
	before := tree(t, f.home)
	f.env.opHook = func(i int, o op) error {
		if i == 3 {
			return errors.New("disk full")
		}
		return nil
	}
	if _, err := f.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID}); err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("err %v", err)
	}
	sameTree(t, "after failure", before, tree(t, f.home))
	if _, err := f.c.Placement(ref.ItemID, f.global); !errors.Is(err, catalog.ErrNotFound) {
		t.Fatalf("placement after failure: %v", err)
	}
	runs, _ := f.env.Backups.List()
	if len(runs) != 1 || runs[0].RestoredBy != "abort" {
		t.Fatalf("runs %+v", runs)
	}
}

func TestProjectionRefusesALinkAnywhereOnTheWayAndOnDeactivate(t *testing.T) {
	f := newFixture(t)
	repo, _ := repoWithWorktree(t)
	shared := filepath.Join(t.TempDir(), "shared-claude")
	os.MkdirAll(filepath.Join(shared, "skills"), 0o755)
	os.WriteFile(filepath.Join(shared, "skills", "README.md"), []byte("# shared\n"), 0o644)
	os.Symlink(shared, filepath.Join(repo, ".claude"))
	target := tree(t, shared)
	ws := f.project(repo)
	ref := f.skill("release-notes", releaseNotesFiles()...)
	res, err := f.env.Activate(api.ActionRequest{Action: api.ActionAddToProject, ItemID: ref.ItemID, WorkspaceID: ws, Tools: []string{"Claude"}})
	if err != nil || !strings.Contains(res.Refused, filepath.Join(repo, ".claude")+" linked to "+shared+": take over or unlink first") {
		t.Fatalf("refused %q, err %v", res.Refused, err)
	}
	sameTree(t, "linked .claude", target, tree(t, shared))

	f.ok(f.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID, Tools: []string{"Claude"}}))
	root := filepath.Join(f.homes.Claude, "skills", "release-notes")
	elsewhere := filepath.Join(t.TempDir(), "release-notes")
	if err := os.Rename(root, elsewhere); err != nil {
		t.Fatal(err)
	}
	os.Symlink(elsewhere, root)
	moved := tree(t, elsewhere)
	res, err = f.env.Deactivate(api.ActionRequest{Action: api.ActionDeactivate, ItemID: ref.ItemID, WorkspaceID: f.global})
	if err != nil || !strings.Contains(res.Refused, root+" "+driftRefusal) {
		t.Fatalf("deactivate through link: refused %q, err %v", res.Refused, err)
	}
	sameTree(t, "relinked root", moved, tree(t, elsewhere))
	if p, _ := f.c.Placement(ref.ItemID, f.global); p.State != "active" {
		t.Fatalf("placement %+v", p)
	}
}
