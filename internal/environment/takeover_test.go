package environment

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"appraisal/internal/api"
	"appraisal/internal/ingest"
	"github.com/Duro-Labs/project-appraisal/agent-inventory/scan"
)

func writeSkill(t *testing.T, root, body string) {
	t.Helper()
	os.MkdirAll(root, 0o755)
	if err := os.WriteFile(filepath.Join(root, "SKILL.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) scan(workspaces ...string) {
	f.t.Helper()
	cfg := scan.Config{ClaudeHome: f.homes.Claude, CodexHome: f.homes.Codex, CursorHome: f.homes.Cursor, SharedHome: f.homes.Agents, Workspaces: workspaces}
	if _, err := ingest.Scan(f.c, ingest.LocalConfig{Scan: cfg, Host: "h"}); err != nil {
		f.t.Fatal(err)
	}
}

func TestTakeOverGlobalRemovesOnlyUnmanagedCatalogSkills(t *testing.T) {
	f := newFixture(t)
	skills := filepath.Join(f.homes.Claude, "skills")
	writeSkill(t, filepath.Join(skills, "lint-rules"), "# Lint rules\n")
	writeSkill(t, filepath.Join(skills, "edited-later"), "# Edited later\n")
	writeSkill(t, filepath.Join(skills, "synced", "shipped"), "# Shipped by the tool\n")
	writeSkill(t, filepath.Join(f.homes.Codex, "skills", ".system", "installer"), "# Installer\n")
	elsewhere := filepath.Join(t.TempDir(), "linked")
	writeSkill(t, elsewhere, "# Linked\n")
	os.Symlink(elsewhere, filepath.Join(skills, "linked"))
	hermes := filepath.Join(t.TempDir(), "hermes-skills")
	os.MkdirAll(hermes, 0o755)
	f.env.HermesSkills = hermes
	os.Symlink(filepath.Join(skills, "lint-rules"), filepath.Join(hermes, "lint-rules"))
	f.scan()
	writeSkill(t, filepath.Join(skills, "edited-later"), "# Edited after the scan\n")
	writeSkill(t, filepath.Join(skills, "after-scan"), "# Not scanned\n")
	managed := f.skill("release-notes", releaseNotesFiles()...)
	f.ok(f.env.Do(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: managed.ItemID, Tools: []string{"Claude"}}))
	before := tree(t, f.home)
	target := tree(t, elsewhere)

	dry := f.ok(f.env.Do(api.ActionRequest{Action: api.ActionTakeOver, WorkspaceID: f.global, DryRun: true}))
	sameTree(t, "dry run", before, tree(t, f.home))
	ops := map[string]string{}
	for _, ch := range dry.Changes {
		ops[filepath.Base(ch.Path)] = ch.Op
	}
	if ops["lint-rules"] != "remove_tree" || ops["linked"] != "remove" || len(ops) != 2 {
		t.Fatalf("changes %+v", dry.Changes)
	}
	joined := strings.Join(dry.Warnings, "\n")
	for _, want := range []string{"edited-later changed since the last scan", "after-scan is not in the catalog", "Hermes link"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("warnings lack %q:\n%s", want, joined)
		}
	}

	res := f.ok(f.env.Do(api.ActionRequest{Action: api.ActionTakeOver, WorkspaceID: f.global}))
	for name, want := range map[string]bool{"lint-rules": false, "linked": false, "edited-later": true, "after-scan": true, "synced": true, "release-notes": true} {
		if _, err := os.Lstat(filepath.Join(skills, name)); (err == nil) != want {
			t.Fatalf("%s present=%v, want %v", name, err == nil, want)
		}
	}
	sameTree(t, "link target after take-over", target, tree(t, elsewhere))
	if _, err := os.Stat(filepath.Join(f.homes.Codex, "skills", ".system", "installer", "SKILL.md")); err != nil {
		t.Fatal("a shipped skill was removed")
	}
	workspaces, _ := f.env.Workspaces()
	if _, ok := workspaces[0].TakenOver["skill"]; !ok {
		t.Fatalf("take-over not recorded: %+v", workspaces[0])
	}
	f.ok(f.env.Do(api.ActionRequest{Action: api.ActionRestoreBackup, Run: res.Run}))
	sameTree(t, "after restore", before, tree(t, f.home))
	sameTree(t, "link target after restore", target, tree(t, elsewhere))
	if got, _ := os.Readlink(filepath.Join(skills, "linked")); got != elsewhere {
		t.Fatalf("restored link points at %q", got)
	}
	workspaces, _ = f.env.Workspaces()
	if _, ok := workspaces[0].TakenOver["skill"]; ok {
		t.Fatal("restore left the take-over recorded")
	}
}

func TestTakeOverProjectReachesEveryWorktree(t *testing.T) {
	f := newFixture(t)
	repo, worktree := repoWithWorktree(t)
	for _, dir := range []string{repo, worktree} {
		writeSkill(t, filepath.Join(dir, ".claude", "skills", "lint-rules"), "# Lint rules\n")
	}
	writeSkill(t, filepath.Join(repo, ".claude", "skills", "team-notes"), "# Team notes\n")
	git(t, repo, "add", ".claude/skills/team-notes/SKILL.md")
	git(t, repo, "commit", "-qm", "track team-notes")
	f.scan(repo, worktree)
	ws := f.project(repo, worktree)
	res := f.ok(f.env.Do(api.ActionRequest{Action: api.ActionTakeOver, WorkspaceID: ws}))
	for _, dir := range []string{repo, worktree} {
		if _, err := os.Stat(filepath.Join(dir, ".claude", "skills", "lint-rules")); !os.IsNotExist(err) {
			t.Fatalf("%s kept lint-rules: %v", dir, err)
		}
	}
	if _, err := os.Stat(filepath.Join(repo, ".claude", "skills", "team-notes", "SKILL.md")); err != nil {
		t.Fatal("a git-tracked skill was removed")
	}
	if !strings.Contains(strings.Join(res.Warnings, "\n"), "tracked in git") {
		t.Fatalf("no tracked-root warning: %+v", res.Warnings)
	}
	if res, _ := f.env.Do(api.ActionRequest{Action: api.ActionTakeOver, WorkspaceID: ws, Kind: "hook"}); res.Refused != "only Global hooks can be taken over in this phase" {
		t.Fatalf("hook take-over: %+v", res)
	}
}

func TestTakeOverLeavesFoldersHoldingFilesOutsideTheCatalog(t *testing.T) {
	f := newFixture(t)
	skills := filepath.Join(f.homes.Claude, "skills")
	writeSkill(t, filepath.Join(skills, "lint-rules"), "# Lint rules\n")
	writeSkill(t, filepath.Join(skills, "with-git"), "# With git\n")
	writeSkill(t, filepath.Join(skills, "with-venv"), "# With venv\n")
	f.scan()
	unpushed := filepath.Join(skills, "with-git", ".git", "unpushed")
	venv := filepath.Join(skills, "with-venv", "sub", ".venv", "lib")
	for _, p := range []string{unpushed, venv} {
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte("work\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	res := f.ok(f.env.Do(api.ActionRequest{Action: api.ActionTakeOver, WorkspaceID: f.global}))
	for name, want := range map[string]bool{"lint-rules": false, "with-git": true, "with-venv": true} {
		if _, err := os.Lstat(filepath.Join(skills, name)); (err == nil) != want {
			t.Fatalf("%s present=%v, want %v", name, err == nil, want)
		}
	}
	for _, p := range []string{unpushed, venv} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("%s was removed", p)
		}
	}
	joined := strings.Join(res.Warnings, "\n")
	for _, name := range []string{"with-git", "with-venv"} {
		if !strings.Contains(joined, filepath.Join(skills, name)+" holds files outside the catalog; left in place") {
			t.Fatalf("no warning for %s:\n%s", name, joined)
		}
	}
}

func TestTakeOverLeavesFolderHoldingFIFO(t *testing.T) {
	f := newFixture(t)
	root := filepath.Join(f.homes.Claude, "skills", "with-pipe")
	writeSkill(t, root, "# With pipe\n")
	f.scan()
	pipe := filepath.Join(root, "messages")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	res := f.ok(f.env.Do(api.ActionRequest{Action: api.ActionTakeOver, WorkspaceID: f.global}))
	if _, err := os.Lstat(pipe); err != nil {
		t.Fatalf("FIFO was removed: %v", err)
	}
	if !strings.Contains(strings.Join(res.Warnings, "\n"), root+" holds files outside the catalog; left in place") {
		t.Fatalf("missing warning: %+v", res.Warnings)
	}
}

func TestTakeOverRefusesFileAddedAfterPlanning(t *testing.T) {
	f := newFixture(t)
	root := filepath.Join(f.homes.Claude, "skills", "lint-rules")
	writeSkill(t, root, "# Lint rules\n")
	f.scan()
	added := filepath.Join(root, "new.txt")
	f.env.beforeApply = func() error { return os.WriteFile(added, []byte("mine"), 0o644) }
	res, err := f.env.TakeOver(api.ActionRequest{Action: api.ActionTakeOver, WorkspaceID: f.global})
	if err != nil || !strings.Contains(res.Refused, root) {
		t.Fatalf("refusal %q, err %v", res.Refused, err)
	}
	if body, err := os.ReadFile(added); err != nil || string(body) != "mine" {
		t.Fatalf("added file lost: %q, %v", body, err)
	}
}
