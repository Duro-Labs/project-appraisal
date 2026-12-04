package scan

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSnapshotNamesRepoByRemoteAndPathsByHome(t *testing.T) {
	home := t.TempDir()
	repo := filepath.Join(home, "code", "app")
	write(t, filepath.Join(repo, ".git", "config"), "[remote \"origin\"]\n\turl = https://dev:ghp_abcdefghijklmnopqrstuvwxyz0123456789@github.com/Org/App.git\n")
	write(t, filepath.Join(repo, ".claude", "skills", "ship", "SKILL.md"), "ship it")
	shared := filepath.Join(home, ".agents")
	write(t, filepath.Join(shared, "RULES.md"), "rules")
	snap, err := Build(Options{Home: home, Config: Config{SharedHome: shared, Workspaces: []string{repo}}, Content: true})
	if err != nil {
		t.Fatal(err)
	}
	var skill, rule Entry
	for _, e := range snap.Items {
		switch e.Kind {
		case "skill":
			skill = e
		case "rule":
			rule = e
		}
	}
	if skill.Path != "~/code/app/.claude/skills/ship/SKILL.md" || skill.Scope != "~/code/app" || skill.Repo == nil || skill.Repo.Remote != "github.com/org/app" || skill.Repo.Path != ".claude/skills/ship/SKILL.md" {
		t.Fatalf("skill = %+v repo %+v", skill, skill.Repo)
	}
	if skill.Content == nil || *skill.Content != "ship it" || skill.SHA256 == "" {
		t.Fatalf("skill content = %+v", skill)
	}
	if rule.Path != "~/.agents/RULES.md" || !rule.Global || rule.Repo != nil {
		t.Fatalf("rule = %+v", rule)
	}
	if snap.Counts["skill"] != 1 || snap.Counts["rule"] != 1 || snap.Schema != Schema {
		t.Fatalf("snapshot = %+v", snap)
	}
	out, _ := json.Marshal(snap)
	if strings.Contains(string(out), "ghp_") || strings.Contains(string(out), home) {
		t.Fatalf("snapshot leaks a credential or the absolute home: %s", out)
	}
}

func TestRedactMasksSecretsButKeepsConfigShape(t *testing.T) {
	in := `{"env":{"OPENAI_API_KEY":"sk-proj-abcdefghijklmnopqrstuv","DEBUG":"1","GITHUB_TOKEN":"x"},"auth":{"enabled":true},"hooks":{}}
Authorization: Bearer abcdefghijklmnopqrstuvwxyz
-----BEGIN OPENSSH PRIVATE KEY-----
secretbody
-----END OPENSSH PRIVATE KEY-----`
	out, rules := redact("settings.json", in)
	for _, leaked := range []string{"sk-proj-", `"x"`, "abcdefghijklmnopqrstuvwxyz", "secretbody"} {
		if strings.Contains(out, leaked) {
			t.Fatalf("leaked %q in %s", leaked, out)
		}
	}
	if !strings.Contains(out, `"DEBUG":"1"`) || !strings.Contains(out, `"auth":{"enabled":true}`) || len(rules) == 0 {
		t.Fatalf("redaction broke shape or reported nothing: %s %v", out, rules)
	}
	if plain, rules := redact("SKILL.md", "Store the token in the vault."); plain != "Store the token in the vault." || len(rules) != 0 {
		t.Fatalf("prose must stay intact: %q %v", plain, rules)
	}
}

func TestScanReposFindsReposAndSkipsDependencyDirs(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "client", "api", ".git", "HEAD"), "ref")
	write(t, filepath.Join(root, "client", "web", "node_modules", "dep", ".git", "HEAD"), "ref")
	write(t, filepath.Join(root, "solo", ".git", "HEAD"), "ref")
	got := ScanRepos(root, 3)
	want := []string{filepath.Join(root, "client", "api"), filepath.Join(root, "solo")}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("repos = %v, want %v", got, want)
	}
}

func TestSessionWorkspacesReadsClaudeAndCodexCwds(t *testing.T) {
	root := t.TempDir()
	claude, codex := filepath.Join(root, "projects"), filepath.Join(root, "codex")
	write(t, filepath.Join(claude, "-a", "s.jsonl"), "{\"type\":\"summary\"}\n{\"cwd\":\"/work/a\",\"type\":\"user\"}\n")
	write(t, filepath.Join(codex, "sessions", "2026", "rollout-x.jsonl"), "{\"type\":\"session_meta\",\"payload\":{\"cwd\":\"/work/b\"}}\n")
	write(t, filepath.Join(codex, "sessions", "2026", "other.jsonl"), "{\"payload\":{\"cwd\":\"/work/ignored\"}}\n")
	got := SessionWorkspaces(SessionHomes{ClaudeProjects: claude, CodexHome: codex})
	if strings.Join(got, ",") != "/work/a,/work/b" {
		t.Fatalf("workspaces = %v", got)
	}
}

func TestPrunedClaudeProjectStillNamesItsFolder(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "client_x", "app-v2", ".site")
	write(t, filepath.Join(project, "README"), "")
	write(t, filepath.Join(root, "client-x", "README"), "")
	claude := filepath.Join(root, "projects")
	write(t, filepath.Join(claude, claudeProjectName(project), "memory", "MEMORY.md"), "remembered")
	got := SessionWorkspaces(SessionHomes{ClaudeProjects: claude})
	if len(got) != 1 || got[0] != project {
		t.Fatalf("workspaces = %v, want [%s]", got, project)
	}
}

func TestNormalizeRemote(t *testing.T) {
	for in, want := range map[string]string{
		"git@github.com:Org/App.git":                "github.com/org/app",
		"https://user:pw@gitlab.com/Group/Sub/Repo": "gitlab.com/group/sub/repo",
		"ssh://git@bitbucket.org:22/team/repo.git":  "bitbucket.org/team/repo",
		"https://github.com/org/app/":               "github.com/org/app",
	} {
		if got := normalizeRemote(in); got != want {
			t.Errorf("%s = %s, want %s", in, got, want)
		}
	}
}

func TestSnapshotListsEveryToolHome(t *testing.T) {
	home := t.TempDir()
	cfg := Config{ClaudeHome: filepath.Join(home, ".claude"), CodexHome: filepath.Join(home, ".codex"), CursorHome: filepath.Join(home, ".cursor"),
		HermesHome: filepath.Join(home, ".hermes"), SharedHome: filepath.Join(home, ".agents")}
	snap, err := Build(Options{Home: home, Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"claude": "~/.claude", "codex": "~/.codex", "cursor": "~/.cursor", "hermes": "~/.hermes", "shared": "~/.agents"}
	for tool, dir := range want {
		if snap.Homes[tool] != dir {
			t.Errorf("homes[%s] = %q, want %q", tool, snap.Homes[tool], dir)
		}
	}
}
