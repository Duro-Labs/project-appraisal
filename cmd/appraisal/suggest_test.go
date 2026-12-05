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

func TestEnvSuggestTagsMatchesAndPlaces(t *testing.T) {
	home := t.TempDir()
	homes := locations.Homes{Claude: filepath.Join(home, ".claude"), Codex: filepath.Join(home, ".codex"), Cursor: filepath.Join(home, ".cursor"), Agents: filepath.Join(home, ".agents")}
	for _, name := range []string{"go-style", "php-style", "fresh-skill", "shared-skill"} {
		skill := filepath.Join(homes.Claude, "skills", name, "SKILL.md")
		os.MkdirAll(filepath.Dir(skill), 0o755)
		os.WriteFile(skill, []byte("---\ndescription: about "+name+"\n---\n# "+name+"\n"), 0o644)
	}
	proj := filepath.Join(home, "repos", "app")
	os.MkdirAll(proj, 0o755)
	os.WriteFile(filepath.Join(proj, "go.mod"), []byte("module example\n"), 0o644)
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "--allow-empty", "-m", "i"}} {
		if out, err := exec.Command("git", append([]string{"-C", proj}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	tags := filepath.Join(t.TempDir(), "tags.tsv")
	os.WriteFile(tags, []byte("# kind\tid\ttags\tsource\nskill\tgo-style\tstack:go\tseed\nskill\tphp-style\tstack:php\tseed\n"), 0o644)
	data := filepath.Join(t.TempDir(), "data")
	table := filepath.Join(t.TempDir(), "locations.json")
	os.WriteFile(table, []byte(`{"Locations":[{"ID":"p-claude","Kind":"skill","Scope":"project","Dir":"{ws}/.claude/skills","Tools":["Claude","Codex","Cursor","Hermes"],"Confirmed":true}]}`), 0o644)
	var out bytes.Buffer
	cat := catalogEnv{Home: home, DataDir: data, Host: "h", CodexHome: homes.Codex, Out: &out,
		Scan: scan.Config{ClaudeHome: homes.Claude, CodexHome: homes.Codex, CursorHome: homes.Cursor, SharedHome: homes.Agents}}
	if err := runCatalog([]string{"scan", "--no-sessions", "--no-set-repos", "--workspace", proj}, cat); err != nil {
		t.Fatal(err)
	}
	var asked []string
	env := envEnv{Home: home, DataDir: data, Host: "h", Homes: homes, Out: &out, TagsFile: tags, Ask: func(prompt string) (string, error) {
		asked = append(asked, prompt)
		return "skill\tfresh-skill\tcore\n", nil
	}}
	out.Reset()
	if err := runEnv([]string{"suggest", proj, "--locations", table}, env); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{"Detected: git go", "CORE (any project)", "fresh-skill", "STACK: go", "go-style", "To place the 2 suggested item(s)"} {
		if !strings.Contains(got, want) {
			t.Fatalf("output lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "php-style") || len(asked) != 1 || !strings.Contains(asked[0], "skill\tfresh-skill\t") {
		t.Fatalf("output:\n%s\nasked %q", got, asked)
	}
	if body, _ := os.ReadFile(tags); !strings.Contains(string(body), "skill\tfresh-skill\tcore\tauto") {
		t.Fatalf("tags file:\n%s", body)
	}
	out.Reset()
	if err := runEnv([]string{"suggest", proj, "--no-model", "--locations", table, "--apply"}, env); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "placed skill go-style") || len(asked) != 1 {
		t.Fatalf("apply:\n%s", out.String())
	}
	if _, err := os.Stat(filepath.Join(proj, ".claude", "skills", "go-style", "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	global := filepath.Join(t.TempDir(), "global.json")
	os.WriteFile(global, []byte(`{"Locations":[{"ID":"claude","Kind":"skill","Scope":"global","Dir":"{claude}/skills","Tools":["Claude","Codex","Cursor","Hermes"],"Confirmed":true},{"ID":"p-claude","Kind":"skill","Scope":"project","Dir":"{ws}/.claude/skills","Tools":["Claude","Codex","Cursor","Hermes"],"Confirmed":true}]}`), 0o644)
	if err := runEnv([]string{"take-over", "global", "--locations", global, "--apply"}, env); err != nil {
		t.Fatal(err)
	}
	if err := runEnv([]string{"activate", "skill:shared-skill", "global", "--locations", global, "--apply"}, env); err != nil {
		t.Fatal(err)
	}
	f, _ := os.OpenFile(tags, os.O_APPEND|os.O_WRONLY, 0o644)
	f.WriteString("skill\tshared-skill\tcore\tyou\n")
	f.Close()
	out.Reset()
	if err := runEnv([]string{"suggest", proj, "--no-model", "--locations", global}, env); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Everything suggested is already placed") || !strings.Contains(out.String(), "[placed] about shared-skill") {
		t.Fatalf("second run:\n%s", out.String())
	}
}
