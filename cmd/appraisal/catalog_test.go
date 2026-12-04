package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Duro-Labs/project-appraisal/agent-inventory/scan"
)

func TestCatalogScanImportStatus(t *testing.T) {
	home := t.TempDir()
	skill := filepath.Join(home, ".claude", "skills", "release-notes", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(skill), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(skill, []byte("# Release notes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	env := catalogEnv{Home: home, DataDir: filepath.Join(t.TempDir(), "data"), Host: "h", CodexHome: filepath.Join(home, ".codex"), Out: &out,
		Scan: scan.Config{ClaudeHome: filepath.Join(home, ".claude"), CodexHome: filepath.Join(home, ".codex"), CursorHome: filepath.Join(home, ".cursor"), SharedHome: filepath.Join(home, ".agents")}}
	if err := runCatalog([]string{"scan", "--no-sessions", "--no-set-repos"}, env); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "this machine: 1 listed · 1 in catalog (1 new items, 1 new versions)") {
		t.Fatalf("scan output: %s", out.String())
	}
	inventory := filepath.Join(t.TempDir(), "inventory.json")
	if err := os.WriteFile(inventory, []byte(`{"schema":"agent-inventory/1","host":"teammate-laptop","user":"teammate","items":[{"kind":"skill","tool":"Claude","name":"release-notes","scope":"Global","global":true,"path":"~/.claude/skills/release-notes/SKILL.md","content":"# Release notes\n"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := runCatalog([]string{"import", inventory}, env); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := runCatalog([]string{"status"}, env); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"teammate@teammate-laptop", "unmanaged 1", "unaccounted 0"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("status lacks %q: %s", want, out.String())
		}
	}
	if err := runCatalog([]string{"import"}, env); err == nil {
		t.Fatal("import without a file accepted")
	}
}
