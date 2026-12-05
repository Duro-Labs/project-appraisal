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

func TestEnvParityCommands(t *testing.T) {
	home := t.TempDir()
	homes := locations.Homes{Claude: filepath.Join(home, ".claude"), Codex: filepath.Join(home, ".codex"), Cursor: filepath.Join(home, ".cursor"), Agents: filepath.Join(home, ".agents")}
	for _, name := range []string{"a-skill", "b-skill"} {
		skill := filepath.Join(homes.Claude, "skills", name, "SKILL.md")
		os.MkdirAll(filepath.Dir(skill), 0o755)
		os.WriteFile(skill, []byte("---\ndescription: does "+name+"\n---\n# "+name+"\n"), 0o644)
	}
	proj := filepath.Join(home, "repos", "app")
	os.MkdirAll(proj, 0o755)
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "--allow-empty", "-m", "i"}} {
		if out, err := exec.Command("git", append([]string{"-C", proj}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	data := filepath.Join(t.TempDir(), "data")
	table := filepath.Join(t.TempDir(), "locations.json")
	os.WriteFile(table, []byte(`{"Locations":[{"ID":"claude","Kind":"skill","Scope":"global","Dir":"{claude}/skills","Tools":["Claude"],"Confirmed":true},{"ID":"claude-p","Kind":"skill","Scope":"project","Dir":"{ws}/.claude/skills","Tools":["Claude"],"Confirmed":true}]}`), 0o644)
	var out bytes.Buffer
	cat := catalogEnv{Home: home, DataDir: data, Host: "h", CodexHome: homes.Codex, Out: &out,
		Scan: scan.Config{ClaudeHome: homes.Claude, CodexHome: homes.Codex, CursorHome: homes.Cursor, SharedHome: homes.Agents}}
	if err := runCatalog([]string{"scan", "--no-sessions", "--no-set-repos", "--workspace", proj}, cat); err != nil {
		t.Fatal(err)
	}
	env := envEnv{Home: home, DataDir: data, Host: "h", Homes: homes, Out: &out}
	run := func(args ...string) string {
		t.Helper()
		out.Reset()
		if err := runEnv(append(args, "--locations", table), env); err != nil {
			t.Fatalf("env %v: %v\n%s", args, err, out.String())
		}
		if strings.HasPrefix(out.String(), "refused") {
			t.Fatalf("env %v: %s", args, out.String())
		}
		return out.String()
	}
	runCat := func(args ...string) string {
		t.Helper()
		out.Reset()
		if err := runCatalog(args, cat); err != nil {
			t.Fatalf("catalog %v: %v", args, err)
		}
		return out.String()
	}
	if got := run("take-over", "global", "--apply"); !strings.Contains(got, "APPLIED") {
		t.Fatalf("take-over:\n%s", got)
	}
	run("activate", "skill:a-skill", "global", "--tools", "Claude", "--apply")
	run("activate", "skill:b-skill", "global", "--tools", "Claude", "--apply")
	list := runCat("list", "--kind", "skill")
	if !strings.Contains(list, "skill:a-skill") || !strings.Contains(list, "does b-skill") {
		t.Fatalf("catalog list:\n%s", list)
	}
	if got := runCat("show", "skill:a-skill"); !strings.Contains(got, "# a-skill") || !strings.Contains(got, "SKILL.md") {
		t.Fatalf("catalog show:\n%s", got)
	}
	if got := run("status", "global"); !strings.Contains(got, "active  skill  a-skill") {
		t.Fatalf("status:\n%s", got)
	}
	run("deactivate", "skill:b-skill", "global", "--apply")
	if got := run("status", "global"); !strings.Contains(got, "inactive  skill  b-skill") {
		t.Fatalf("status after deactivate:\n%s", got)
	}
	if _, err := os.Stat(filepath.Join(homes.Claude, "skills", "b-skill")); !os.IsNotExist(err) {
		t.Fatal("deactivate kept the skill")
	}
	run("activate", "skill:b-skill", proj, "--tools", "Claude", "--apply")
	if _, err := os.Stat(filepath.Join(proj, ".claude", "skills", "b-skill", "SKILL.md")); err != nil {
		t.Fatalf("activate in project: %v", err)
	}
	if got := run("imports", proj); !strings.Contains(got, "b-skill") || strings.Contains(got, "a-skill") {
		t.Fatalf("imports:\n%s", got)
	}
	if got := run("blank", proj, "--apply"); !strings.Contains(got, "a-skill") {
		t.Fatalf("blank:\n%s", got)
	}
	settings, _ := os.ReadFile(filepath.Join(proj, ".claude", "settings.local.json"))
	if !strings.Contains(string(settings), `"a-skill": "off"`) || strings.Contains(string(settings), "b-skill") {
		t.Fatalf("blank settings:\n%s", settings)
	}
	run("blank", proj, "--undo", "--apply")
	if _, err := os.Stat(filepath.Join(proj, ".claude", "settings.local.json")); !os.IsNotExist(err) {
		t.Fatal("undo kept settings.local.json")
	}
}
