package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"appraisal/internal/catalog"
	"appraisal/internal/locations"
	"appraisal/internal/store"
	"github.com/Duro-Labs/project-appraisal/agent-inventory/scan"
)

func TestEnvTakeOverDryRunThenApplyThenRestore(t *testing.T) {
	home := t.TempDir()
	skill := filepath.Join(home, ".claude", "skills", "lint-rules", "SKILL.md")
	os.MkdirAll(filepath.Dir(skill), 0o755)
	os.WriteFile(skill, []byte("# Lint rules\n"), 0o644)
	data := filepath.Join(t.TempDir(), "data")
	homes := locations.Homes{Claude: filepath.Join(home, ".claude"), Codex: filepath.Join(home, ".codex"), Cursor: filepath.Join(home, ".cursor"), Agents: filepath.Join(home, ".agents")}
	table := filepath.Join(t.TempDir(), "locations.json")
	os.WriteFile(table, []byte(`{"Locations":[{"ID":"claude","Kind":"skill","Scope":"global","Dir":"{claude}/skills","Tools":["Claude","Cursor"],"Confirmed":true}]}`), 0o644)
	var out bytes.Buffer
	cat := catalogEnv{Home: home, DataDir: data, Host: "h", CodexHome: homes.Codex, Out: &out,
		Scan: scan.Config{ClaudeHome: homes.Claude, CodexHome: homes.Codex, CursorHome: homes.Cursor, SharedHome: homes.Agents}}
	if err := runCatalog([]string{"scan", "--no-sessions", "--no-set-repos"}, cat); err != nil {
		t.Fatal(err)
	}
	env := envEnv{Home: home, DataDir: data, Host: "h", Homes: homes, Out: &out}
	out.Reset()
	if err := runEnv([]string{"take-over", "global", "--locations", table}, env); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "DRY RUN") || !strings.Contains(out.String(), "remove_tree  "+filepath.Dir(skill)) {
		t.Fatalf("dry run output:\n%s", out.String())
	}
	if _, err := os.Stat(skill); err != nil {
		t.Fatal("dry run removed the skill")
	}
	out.Reset()
	if err := runEnv([]string{"take-over", "global", "--locations", table, "--apply"}, env); err != nil {
		t.Fatal(err)
	}
	run := ""
	for _, line := range strings.Split(out.String(), "\n") {
		if after, ok := strings.CutPrefix(line, "APPLIED — backup run "); ok {
			run = after
		}
	}
	if run == "" {
		t.Fatalf("no run id:\n%s", out.String())
	}
	if _, err := os.Stat(skill); !os.IsNotExist(err) {
		t.Fatal("apply kept the skill")
	}
	out.Reset()
	if err := runEnv([]string{"backups"}, env); err != nil || !strings.Contains(out.String(), run) {
		t.Fatalf("backups: %v\n%s", err, out.String())
	}
	if err := runEnv([]string{"restore", run, "--apply"}, env); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(skill); err != nil {
		t.Fatal("restore did not bring the skill back")
	}
	if err := runEnv([]string{"action", "{not json"}, env); err == nil {
		t.Fatal("bad JSON accepted")
	}
}

func TestEnvRefusesAnUnconfirmedTable(t *testing.T) {
	home := t.TempDir()
	table := filepath.Join(t.TempDir(), "locations.json")
	os.WriteFile(table, []byte(`{"Locations":[{"ID":"claude","Kind":"skill","Scope":"global","Dir":"{claude}/skills","Tools":["Claude","Cursor"],"Confirmed":false}]}`), 0o644)
	var out bytes.Buffer
	env := envEnv{Home: home, DataDir: filepath.Join(t.TempDir(), "data"), Host: "h", Out: &out,
		Homes: locations.Homes{Claude: filepath.Join(home, ".claude"), Codex: filepath.Join(home, ".codex"), Cursor: filepath.Join(home, ".cursor"), Agents: filepath.Join(home, ".agents")}}
	if err := runEnv([]string{"take-over", "global", "--locations", table}, env); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "not confirmed") {
		t.Fatalf("output:\n%s", out.String())
	}
}

func TestEnvUpdateSourcesWithNothingToUpdate(t *testing.T) {
	home := t.TempDir()
	var out bytes.Buffer
	env := envEnv{Home: home, DataDir: filepath.Join(t.TempDir(), "data"), Host: "h", Out: &out,
		Homes: locations.Homes{Claude: filepath.Join(home, ".claude"), Codex: filepath.Join(home, ".codex"), Cursor: filepath.Join(home, ".cursor"), Agents: filepath.Join(home, ".agents")}}
	if err := runEnv([]string{"update-sources"}, env); err != nil {
		t.Fatal(err)
	}
	if out.String() != "nothing follows a newer edit location\n" {
		t.Fatalf("output:\n%s", out.String())
	}
}

func TestEnvTakeOverHookKindFlag(t *testing.T) {
	home := t.TempDir()
	var out bytes.Buffer
	env := envEnv{Home: home, DataDir: filepath.Join(t.TempDir(), "data"), Host: "h", Out: &out,
		Homes: locations.Homes{Claude: filepath.Join(home, ".claude"), Codex: filepath.Join(home, ".codex"), Cursor: filepath.Join(home, ".cursor"), Agents: filepath.Join(home, ".agents")}}
	if err := runEnv([]string{"take-over", "global", "--kind", "hook"}, env); err != nil {
		t.Fatal(err)
	}
	if out.String() != "refused: no unmanaged hook entries to take over\n" {
		t.Fatalf("output: %q", out.String())
	}
}

func TestEnvUpdateSourcesPrintsFinishedUpdatesBeforeAnError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes into read-only folders")
	}
	home := t.TempDir()
	homes := locations.Homes{Claude: filepath.Join(home, ".claude"), Codex: filepath.Join(home, ".codex"), Cursor: filepath.Join(home, ".cursor"), Agents: filepath.Join(home, ".agents")}
	for _, name := range []string{"a-skill", "b-skill"} {
		skill := filepath.Join(homes.Claude, "skills", name, "SKILL.md")
		os.MkdirAll(filepath.Dir(skill), 0o755)
		os.WriteFile(skill, []byte("# "+name+"\n"), 0o644)
	}
	data := filepath.Join(t.TempDir(), "data")
	table := filepath.Join(t.TempDir(), "locations.json")
	os.WriteFile(table, []byte(`{"Locations":[{"ID":"claude","Kind":"skill","Scope":"global","Dir":"{claude}/skills","Tools":["Claude","Cursor"],"Confirmed":true}]}`), 0o644)
	var out bytes.Buffer
	cat := catalogEnv{Home: home, DataDir: data, Host: "h", CodexHome: homes.Codex, Out: &out,
		Scan: scan.Config{ClaudeHome: homes.Claude, CodexHome: homes.Codex, CursorHome: homes.Cursor, SharedHome: homes.Agents}}
	if err := runCatalog([]string{"scan", "--no-sessions", "--no-set-repos"}, cat); err != nil {
		t.Fatal(err)
	}
	env := envEnv{Home: home, DataDir: data, Host: "h", Homes: homes, Out: &out}
	if err := runEnv([]string{"take-over", "global", "--locations", table, "--apply"}, env); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(data, "appraisal.db"))
	if err != nil {
		t.Fatal(err)
	}
	c, err := catalog.Open(st.DB())
	if err != nil {
		t.Fatal(err)
	}
	items, err := c.Items(catalog.ItemFilter{Kind: "skill"})
	if err != nil || len(items) != 2 {
		t.Fatalf("items %+v %v", items, err)
	}
	for _, it := range items {
		dir := filepath.Join(home, "edit", it.Name)
		os.MkdirAll(dir, 0o755)
		os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("# "+it.Name+" edited\n"), 0o644)
		if err := c.SetItemSource(it.ID, dir); err != nil {
			t.Fatal(err)
		}
	}
	st.Close()
	for _, it := range items {
		if err := runEnv([]string{"action", fmt.Sprintf(`{"Action":"make_global","ItemID":%d,"Tools":["Claude"]}`, it.ID), "--locations", table, "--apply"}, env); err != nil {
			t.Fatal(err)
		}
	}
	locked := filepath.Join(homes.Claude, "skills", "b-skill")
	if err := os.Chmod(locked, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(locked, 0o755) })
	out.Reset()
	err = runEnv([]string{"update-sources", "--locations", table, "--apply"}, env)
	if err == nil {
		t.Fatalf("no error from the failing update:\n%s", out.String())
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 1 || !strings.HasPrefix(lines[0], "a-skill  Global  ") || strings.TrimPrefix(lines[0], "a-skill  Global  ") == "" {
		t.Fatalf("output before the error:\n%s", out.String())
	}
}

func TestEnvExcludeAndPluginTakeOverCommands(t *testing.T) {
	home := t.TempDir()
	var out bytes.Buffer
	env := envEnv{Home: home, DataDir: filepath.Join(t.TempDir(), "data"), Host: "h", Out: &out,
		Homes: locations.Homes{Claude: filepath.Join(home, ".claude"), Codex: filepath.Join(home, ".codex"), Cursor: filepath.Join(home, ".cursor"), Agents: filepath.Join(home, ".agents")}}
	if err := runEnv([]string{"take-over", "global", "--kind", "plugin"}, env); err != nil {
		t.Fatal(err)
	}
	if out.String() != "refused: no unmanaged plugin switches to take over\n" {
		t.Fatalf("take-over output: %q", out.String())
	}
	if err := runEnv([]string{"exclude", "plugin:nothing@market", "global"}, env); err == nil || !strings.Contains(err.Error(), `no item "plugin:nothing@market"`) {
		t.Fatalf("unknown item: %v", err)
	}
}

func TestEnvTakeOverMemoryKindAndExpect(t *testing.T) {
	home := t.TempDir()
	app := filepath.Join(home, "projects", "example-app")
	os.MkdirAll(app, 0o755)
	homes := locations.Homes{Claude: filepath.Join(home, ".claude"), Codex: filepath.Join(home, ".codex"), Cursor: filepath.Join(home, ".cursor"), Agents: filepath.Join(home, ".agents")}
	memory := filepath.Join(homes.Claude, "projects", scan.ClaudeProjectName(app), "memory")
	os.MkdirAll(memory, 0o755)
	os.WriteFile(filepath.Join(memory, "deploy-notes.md"), []byte("---\nname: Deploy notes\n---\nInvented fact.\n"), 0o644)
	os.WriteFile(filepath.Join(memory, "MEMORY.md"), []byte("- [Deploy notes](deploy-notes.md)\n"), 0o644)
	data := filepath.Join(t.TempDir(), "data")
	var out bytes.Buffer
	cat := catalogEnv{Home: home, DataDir: data, Host: "h", CodexHome: homes.Codex, Out: &out,
		Scan: scan.Config{ClaudeHome: homes.Claude, CodexHome: homes.Codex, CursorHome: homes.Cursor, SharedHome: homes.Agents, Workspaces: []string{app}}}
	if err := runCatalog([]string{"scan", "--no-sessions", "--no-set-repos"}, cat); err != nil {
		t.Fatal(err)
	}
	env := envEnv{Home: home, DataDir: data, Host: "h", Homes: homes, Out: &out}
	out.Reset()
	if err := runEnv([]string{"take-over", app, "--kind", "memory"}, env); err != nil {
		t.Fatal(err)
	}
	digest := ""
	for _, line := range strings.Split(out.String(), "\n") {
		if after, ok := strings.CutPrefix(line, "digest "); ok {
			digest = after
		}
	}
	if !strings.Contains(out.String(), "claim_memory") || digest == "" {
		t.Fatalf("dry run output:\n%s", out.String())
	}
	out.Reset()
	if err := runEnv([]string{"take-over", app, "--kind", "memory", "--apply", "--expect", "0000"}, env); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "refused: the plan changed since the dry run") {
		t.Fatalf("stale expect output:\n%s", out.String())
	}
	out.Reset()
	if err := runEnv([]string{"take-over", app, "--kind", "memory", "--apply", "--expect", digest}, env); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "APPLIED") {
		t.Fatalf("apply output:\n%s", out.String())
	}
}

func TestEnvUpdateRulesCommand(t *testing.T) {
	home := t.TempDir()
	var out bytes.Buffer
	env := envEnv{Home: home, DataDir: filepath.Join(t.TempDir(), "data"), Host: "h", Out: &out,
		Homes: locations.Homes{Claude: filepath.Join(home, ".claude"), Codex: filepath.Join(home, ".codex"), Cursor: filepath.Join(home, ".cursor"), Agents: filepath.Join(home, ".agents")}}
	if err := runEnv([]string{"update-rules"}, env); err != nil {
		t.Fatal(err)
	}
	if out.String() != "nothing follows a newer edit location\n" {
		t.Fatalf("output: %q", out.String())
	}
}
