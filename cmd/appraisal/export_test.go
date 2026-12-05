package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"appraisal/internal/catalog"
	"appraisal/internal/locations"
	"appraisal/internal/store"
	"github.com/Duro-Labs/project-appraisal/agent-inventory/scan"
)

func TestCatalogExportRoundTrips(t *testing.T) {
	home := t.TempDir()
	homes := locations.Homes{Claude: filepath.Join(home, ".claude"), Codex: filepath.Join(home, ".codex"), Cursor: filepath.Join(home, ".cursor"), Agents: filepath.Join(home, ".agents")}
	skill := filepath.Join(homes.Claude, "skills", "deploy-notes", "SKILL.md")
	os.MkdirAll(filepath.Dir(skill), 0o755)
	os.WriteFile(skill, []byte("---\ndescription: deploy notes\n---\n# Deploy\n"), 0o644)
	os.WriteFile(filepath.Join(filepath.Dir(skill), "env.sh"), []byte("export API_TOKEN=sk-live-0123456789abcdefghijklmnop\n"), 0o755)
	os.MkdirAll(homes.Agents, 0o755)
	os.WriteFile(filepath.Join(homes.Agents, "RULES.md"), []byte("# Testing\nWrite tests first.\n\n# Style\nShort names.\n"), 0o644)
	data := filepath.Join(t.TempDir(), "data")
	var out bytes.Buffer
	cat := catalogEnv{Home: home, DataDir: data, Host: "h", CodexHome: homes.Codex, Out: &out,
		Scan: scan.Config{ClaudeHome: homes.Claude, CodexHome: homes.Codex, CursorHome: homes.Cursor, SharedHome: homes.Agents}}
	if err := runCatalog([]string{"scan", "--no-sessions", "--no-set-repos"}, cat); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(data, "appraisal.db"))
	if err != nil {
		t.Fatal(err)
	}
	c, _ := catalog.Open(st.DB())
	global, _ := c.GlobalWorkspace()
	for _, key := range []string{"skill:deploy-notes", "rule:RULES.md#testing"} {
		id, err := c.ItemIDByKey(key)
		if err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		v, _ := c.LatestVersion(id)
		if _, err := c.SavePlacement(catalog.PlacementChange{Placement: catalog.Placement{ItemID: id, WorkspaceID: global, VersionID: v, State: "active", Tools: []string{"Claude"}}}); err != nil {
			t.Fatal(err)
		}
	}
	st.Close()
	file := filepath.Join(t.TempDir(), "share.json")
	out.Reset()
	if err := runCatalog([]string{"export", file}, cat); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "1 skills, 1 RULES.md sections, 1 secrets masked") {
		t.Fatalf("export output %q", out.String())
	}
	body, _ := os.ReadFile(file)
	if strings.Contains(string(body), "sk-live-0123456789") || strings.Contains(string(body), "Short names") {
		t.Fatalf("export leaked a secret or an unplaced section:\n%s", body)
	}
	other := catalogEnv{DataDir: filepath.Join(t.TempDir(), "data"), Out: &out}
	if err := runCatalog([]string{"import", file}, other); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := runCatalog([]string{"list"}, other); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"skill:deploy-notes", "rule:RULES.md#testing"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("import lacks %s:\n%s", want, out.String())
		}
	}
}
