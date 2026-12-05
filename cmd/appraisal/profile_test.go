package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"appraisal/internal/locations"
	"github.com/Duro-Labs/project-appraisal/agent-inventory/scan"
)

func TestEnvProfileSaveApplyRemove(t *testing.T) {
	home := t.TempDir()
	homes := locations.Homes{Claude: filepath.Join(home, ".claude"), Codex: filepath.Join(home, ".codex"), Cursor: filepath.Join(home, ".cursor"), Agents: filepath.Join(home, ".agents")}
	for _, name := range []string{"a-skill", "b-skill"} {
		skill := filepath.Join(homes.Claude, "skills", name, "SKILL.md")
		os.MkdirAll(filepath.Dir(skill), 0o755)
		os.WriteFile(skill, []byte("# "+name+"\n"), 0o644)
	}
	var repos []string
	for _, name := range []string{"one", "two"} {
		dir := filepath.Join(home, "repos", name)
		os.MkdirAll(dir, 0o755)
		for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "--allow-empty", "-m", "i"}} {
			if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
				t.Fatalf("git %v: %s", args, out)
			}
		}
		repos = append(repos, dir)
	}
	data := filepath.Join(t.TempDir(), "data")
	table := filepath.Join(t.TempDir(), "locations.json")
	os.WriteFile(table, []byte(`{"Locations":[{"ID":"p-claude","Kind":"skill","Scope":"project","Dir":"{ws}/.claude/skills","Tools":["Claude"],"Confirmed":true}]}`), 0o644)
	var out bytes.Buffer
	cat := catalogEnv{Home: home, DataDir: data, Host: "h", CodexHome: homes.Codex, Out: &out,
		Scan: scan.Config{ClaudeHome: homes.Claude, CodexHome: homes.Codex, CursorHome: homes.Cursor, SharedHome: homes.Agents}}
	if err := runCatalog([]string{"scan", "--no-sessions", "--no-set-repos", "--workspace", repos[0], "--workspace", repos[1]}, cat); err != nil {
		t.Fatal(err)
	}
	env := envEnv{Home: home, DataDir: data, Host: "h", Homes: homes, Out: &out}
	run := func(args ...string) string {
		t.Helper()
		out.Reset()
		if err := runEnv(append(args, "--locations", table), env); err != nil {
			t.Fatalf("env %v: %v\n%s", args, err, out.String())
		}
		return out.String()
	}
	run("activate", "skill:a-skill", repos[0], "--tools", "Claude", "--apply")
	run("activate", "skill:b-skill", repos[0], "--tools", "Claude", "--apply")
	if got := run("profile", "save", "web", repos[0]); !strings.Contains(got, "would save 2 items") {
		t.Fatalf("dry save:\n%s", got)
	}
	run("profile", "save", "web", repos[0], "--apply")
	if got := run("profile", "show", "web"); got != "skill:a-skill  Claude\nskill:b-skill  Claude\n" {
		t.Fatalf("show:\n%q", got)
	}
	if got := run("profile", "apply", "web", repos[1]); !strings.Contains(got, "would place skill:a-skill") {
		t.Fatalf("dry apply:\n%s", got)
	}
	run("profile", "apply", "web", repos[1], "--apply")
	for _, name := range []string{"a-skill", "b-skill"} {
		if _, err := os.Stat(filepath.Join(repos[1], ".claude", "skills", name, "SKILL.md")); err != nil {
			t.Fatalf("apply: %v", err)
		}
	}
	if got := run("profile", "apply", "web", repos[1], "--apply"); got != "" {
		t.Fatalf("second apply repeated work:\n%s", got)
	}
	run("profile", "remove", "web", repos[1], "--apply")
	if _, err := os.Stat(filepath.Join(repos[1], ".claude", "skills", "a-skill")); !os.IsNotExist(err) {
		t.Fatal("remove kept the skill")
	}
	if got := run("profile", "list"); got != "web  2 items\n" {
		t.Fatalf("list %q", got)
	}
	out.Reset()
	if err := runEnv([]string{"profile", "save", "../x", repos[0]}, env); err == nil {
		t.Fatal("accepted a path as a profile name")
	}
}
