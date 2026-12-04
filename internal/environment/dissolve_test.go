package environment

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"appraisal/internal/api"
	"appraisal/internal/catalog"
	"appraisal/internal/ingest"
)

func commitAll(t *testing.T, dir, message string) {
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-qm", message)
}

func setRepos(t *testing.T, f *fixture) {
	t.Helper()
	skills := filepath.Join(f.homes.Codex, "skills")
	git(t, skills, "init", "-q", "-b", "all")
	writeSkill(t, filepath.Join(skills, "branch-only"), "---\ndescription: Only on the all branch\n---\n# Branch only\n")
	os.WriteFile(filepath.Join(skills, "README.md"), []byte("# sets\n"), 0o644)
	commitAll(t, skills, "all")
	git(t, skills, "checkout", "-q", "-b", "blank")
	git(t, skills, "rm", "-rq", "branch-only")
	git(t, skills, "commit", "-qm", "blank")
	writeSkill(t, filepath.Join(skills, "made-in-session"), "# Made in a session\n")

	hooks := filepath.Join(f.homes.Agents, "claude-hooks")
	os.MkdirAll(hooks, 0o755)
	git(t, hooks, "init", "-q", "-b", "all")
	os.WriteFile(filepath.Join(hooks, "hooks.json"), []byte(`{"hooks":{}}`), 0o644)
	os.WriteFile(filepath.Join(hooks, "README.md"), []byte("# hooks\n"), 0o644)
	commitAll(t, hooks, "all")

	rules := filepath.Join(f.homes.Agents, "codex-rules")
	os.MkdirAll(filepath.Join(rules, "rules"), 0o755)
	git(t, rules, "init", "-q", "-b", "all")
	os.WriteFile(filepath.Join(rules, "AGENTS.md"), []byte("# Rules\n\nShort sentences.\n"), 0o644)
	os.WriteFile(filepath.Join(rules, "rules", "default.rules"), []byte("prefix_rule(pattern=[\"ls\"])\n"), 0o600)
	commitAll(t, rules, "all")
	os.Symlink(filepath.Join(rules, "AGENTS.md"), filepath.Join(f.homes.Codex, "AGENTS.md"))
	os.Symlink(filepath.Join(rules, "rules"), filepath.Join(f.homes.Codex, "rules"))
}

func TestDissolveSetsKeepsEveryBranchInTheCatalogAndCanBeRestored(t *testing.T) {
	f := newFixture(t)
	setRepos(t, f)
	cfg := DefaultDissolve(f.home, f.homes.Codex)
	before := tree(t, f.home)

	dry, err := f.env.Dissolve(cfg, api.ActionRequest{DryRun: true})
	if err != nil || dry.Result.Refused != "" {
		t.Fatalf("dry run: %+v, %v", dry.Result, err)
	}
	sameTree(t, "dry run", before, tree(t, f.home))
	var ops []string
	for _, ch := range dry.Result.Changes {
		rel, _ := filepath.Rel(f.home, ch.Path)
		ops = append(ops, ch.Op+" "+filepath.ToSlash(rel))
	}
	want := []string{"copy_in .codex/AGENTS.md", "copy_in .codex/rules", "remove_tree .codex/skills/.git", "remove_tree .agents/claude-hooks/.git", "remove_tree .agents/codex-rules/.git"}
	if !slices.Equal(ops, want) {
		t.Fatalf("ops %v\nwant %v", ops, want)
	}
	byName := map[string]RepoReport{}
	for _, r := range dry.Repos {
		byName[r.Name] = r
	}
	if r := byName["codex-skills"]; r.Branch != "blank" || !slices.Equal(r.Branches, []string{"all", "blank"}) || len(r.Unaccounted) != 0 || len(r.WorkingTree) != 1 {
		t.Fatalf("codex-skills report %+v", r)
	}
	if !strings.Contains(strings.Join(dry.Result.Warnings, "\n"), "codex-hooks") {
		t.Fatalf("missing repo not reported: %v", dry.Result.Warnings)
	}

	applied, err := f.env.Dissolve(cfg, api.ActionRequest{})
	if err != nil || applied.Result.Run == "" {
		t.Fatalf("apply: %+v, %v", applied.Result, err)
	}
	for _, dir := range []string{filepath.Join(f.homes.Codex, "skills"), filepath.Join(f.homes.Agents, "claude-hooks"), filepath.Join(f.homes.Agents, "codex-rules")} {
		if _, err := os.Stat(filepath.Join(dir, ".git")); !os.IsNotExist(err) {
			t.Fatalf("%s/.git left: %v", dir, err)
		}
	}
	info, err := os.Lstat(filepath.Join(f.homes.Codex, "AGENTS.md"))
	body, _ := os.ReadFile(filepath.Join(f.homes.Codex, "AGENTS.md"))
	if err != nil || !info.Mode().IsRegular() || string(body) != "# Rules\n\nShort sentences.\n" {
		t.Fatalf("AGENTS.md %v %q", info, body)
	}
	if info, _ := os.Stat(filepath.Join(f.homes.Codex, "rules", "default.rules")); info == nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("rules copy %v", info)
	}
	items, _ := f.c.Items(catalog.ItemFilter{Kind: "skill"})
	found := false
	for _, item := range items {
		found = found || item.Name == "branch-only"
	}
	if !found {
		t.Fatal("branch-only skill is not in the catalog")
	}

	if _, err := f.env.Backups.Restore(applied.Result.Run); err != nil {
		t.Fatal(err)
	}
	sameTree(t, "after restore", before, tree(t, f.home))
}

func TestUnaccountedSeparatesNoiseFromMissingFiles(t *testing.T) {
	found := map[string]bool{"codex-skills@all:a/SKILL.md": true}
	missing, noise := unaccounted("codex-skills", "all", []string{"a/SKILL.md", "b/SKILL.md", "a/.venv/lib/x.py"}, found)
	if !slices.Equal(missing, []string{"all:b/SKILL.md"}) || !slices.Equal(noise, []string{"all:a/.venv/lib/x.py"}) {
		t.Fatalf("missing %v noise %v", missing, noise)
	}
}

func TestDissolveRefusesRepoBehindALinkedFolder(t *testing.T) {
	for _, name := range []string{"skills-folder", "folder-above"} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			real := filepath.Join(t.TempDir(), "elsewhere")
			os.MkdirAll(real, 0o755)
			var dir string
			var linked string
			if name == "skills-folder" {
				linked = filepath.Join(f.homes.Codex, "skills")
				dir = real
			} else {
				linked = filepath.Join(f.homes.Agents, "nest")
				dir = filepath.Join(real, "claude-hooks")
				os.MkdirAll(dir, 0o755)
			}
			git(t, dir, "init", "-q", "-b", "all")
			os.WriteFile(filepath.Join(dir, "README.md"), []byte("# x\n"), 0o644)
			commitAll(t, dir, "all")
			os.RemoveAll(linked)
			if err := os.Symlink(real, linked); err != nil {
				t.Fatal(err)
			}
			repoDir := linked
			if name == "folder-above" {
				repoDir = filepath.Join(linked, "claude-hooks")
			}
			cfg := DissolveConfig{Repos: []ingest.SetRepo{{Name: "linked-set", Dir: repoDir, Tool: "Claude", Layout: "hooks"}}}
			want := "linked to " + real + ": take over or unlink first"
			for _, dry := range []bool{true, false} {
				res, err := f.env.Dissolve(cfg, api.ActionRequest{DryRun: dry})
				if err != nil || !strings.Contains(res.Result.Refused, want) || res.Result.Run != "" {
					t.Fatalf("dry=%v: %+v, %v", dry, res.Result, err)
				}
				if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
					t.Fatalf("linked repo's .git touched: %v", err)
				}
			}
		})
	}
}

func TestDissolveRefusesGitFolderReplacedByLinkAfterPlanning(t *testing.T) {
	f := newFixture(t)
	setRepos(t, f)
	repo := filepath.Join(f.homes.Codex, "skills")
	gitDir := filepath.Join(repo, ".git")
	moved := filepath.Join(t.TempDir(), "history")
	f.env.beforeApply = func() error {
		if err := os.Rename(gitDir, moved); err != nil {
			return err
		}
		return os.Symlink(moved, gitDir)
	}
	res, err := f.env.Dissolve(DefaultDissolve(f.home, f.homes.Codex), api.ActionRequest{})
	if err != nil || !strings.Contains(res.Result.Refused, gitDir) {
		t.Fatalf("refusal %q, err %v", res.Result.Refused, err)
	}
	if _, err := os.Stat(filepath.Join(moved, "HEAD")); err != nil {
		t.Fatalf("history changed: %v", err)
	}
}
