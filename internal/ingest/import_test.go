package ingest

import (
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func testSHA(body string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(body))) }

func TestImportSchema2KeepsIdentityAndMissingContent(t *testing.T) {
	c := testCatalog(t)
	file := filepath.Join(t.TempDir(), "inventory.json")
	body := `{"schema":"agent-inventory/2","host":"teammate-laptop","user":"teammate","homes":{"claude":"~/.claude","shared":"~/.agents"},"items":[
		{"kind":"skill","tool":"Claude","name":"release-notes","scope":"Global","global":true,"path":"~/.claude/skills/release-notes/SKILL.md","files":[{"path":"SKILL.md","mode":420,"content":"# Release notes\n"},{"path":"big.bin","mode":420,"size":300000,"sha256":"` + strings.Repeat("a", 64) + `"}]},
		{"kind":"skill","tool":"Claude","name":"tidy:brainstorm","scope":"Global","global":true,"path":"~/.claude/plugins/tidy/skills/brainstorm/SKILL.md","plugin":"tidy@example-market","files":[{"path":"SKILL.md","mode":420,"content":"# Brainstorm\n"}]},
		{"kind":"rule","tool":"Project","name":"AGENTS.md","scope":"~/code/example-app","path":"~/code/example-app/AGENTS.md","repo":{"remote":"github.com/example-org/example-app","path":"AGENTS.md"},"content":"# Example app\n"},
		{"kind":"memory","tool":"Claude","name":"deploys.md","scope":"~/code/example-app","path":"~/.claude/projects/-home-teammate-code-example-app/memory/deploys.md","content":"# Deploys\n"},
		{"kind":"rule","tool":"Claude","name":"CLAUDE.md","scope":"Global","global":true,"path":"~/.claude/CLAUDE.md","content":"Key: <redacted>","redacted":["api key"]},
		{"kind":"rule","tool":"Codex","name":"AGENTS.md","scope":"Global","global":true,"path":"~/.codex/AGENTS.md","size":300000,"sha256":"` + strings.Repeat("b", 64) + `"},
		{"kind":"rule","tool":"Codex","name":"bad.rules","scope":"Global","global":true,"path":"~/.codex/rules/bad.rules","sha256":"` + testSHA("other") + `","content":"wrong"},
		{"kind":"skill","tool":"Hermes","name":"hermes-only","scope":"Global","global":true,"path":"~/.hermes/skills/x/SKILL.md","files":[{"path":"SKILL.md","content":"# H"}]},
		{"kind":"rule","tool":"Project","name":"CLAUDE.md","scope":"","path":"CLAUDE.md","content":"x"},
		{"kind":"skill","tool":"Codex","name":"skill-installer","scope":"Global","global":true,"path":"~/.codex/skills/.system/skill-installer/SKILL.md","builtin":"Codex"}
	]}`
	writeFixture(t, file, body, 0o644)
	report, err := Import(c, file)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.SourceIDs) != 1 {
		t.Fatalf("source IDs=%v", report.SourceIDs)
	}
	for _, key := range []string{"skill:release-notes", "plugin:tidy@example-market", "repo:github.com/example-org/example-app:AGENTS.md", "repo:github.com/example-org/example-app:memory/deploys.md", "rule:CLAUDE.md", "rule:AGENTS.md"} {
		var n int
		if err := c.DB().QueryRow(`SELECT COUNT(*) FROM catalog_items WHERE key=?`, key).Scan(&n); err != nil || n != 1 {
			t.Errorf("%s: count=%d err=%v", key, n, err)
		}
	}
	var absent int
	if err := c.DB().QueryRow(`SELECT absent FROM catalog_blobs WHERE sha=?`, strings.Repeat("a", 64)).Scan(&absent); err != nil || absent != 1 {
		t.Fatalf("absent=%d err=%v", absent, err)
	}
	if err := c.DB().QueryRow(`SELECT absent FROM catalog_blobs WHERE sha=?`, strings.Repeat("b", 64)).Scan(&absent); err != nil || absent != 1 {
		t.Fatalf("top-level absent=%d err=%v", absent, err)
	}
	for path, prefix := range map[string]string{"~/.hermes/skills/x/SKILL.md": reasonNotCovered, "CLAUDE.md": errNoWorkspace.Error(), "~/.codex/rules/bad.rules": "rejected: "} {
		var reason string
		if err := c.DB().QueryRow(`SELECT reason FROM catalog_findings WHERE path=?`, path).Scan(&reason); err != nil || !strings.HasPrefix(reason, prefix) {
			t.Errorf("%s: reason=%q err=%v", path, reason, err)
		}
	}
	var workspaces int
	if err := c.DB().QueryRow(`SELECT COUNT(*) FROM catalog_workspaces`).Scan(&workspaces); err != nil || workspaces != 0 {
		t.Fatalf("import workspaces=%d err=%v", workspaces, err)
	}
}

func TestImportSchema1AddsSkillOnlyVersion(t *testing.T) {
	c := testCatalog(t)
	file := filepath.Join(t.TempDir(), "inventory.json")
	writeFixture(t, file, `{"schema":"agent-inventory/1","host":"teammate-laptop","user":"teammate","items":[{"kind":"skill","tool":"Claude","name":"release-notes","scope":"Global","global":true,"path":"~/.claude/skills/release-notes/SKILL.md","content":"# Release notes\n"}]}`, 0o644)
	if _, err := Import(c, file); err != nil {
		t.Fatal(err)
	}
	var notes string
	if err := c.DB().QueryRow(`SELECT v.notes FROM catalog_versions v JOIN catalog_items i ON i.id=v.item_id WHERE i.key='skill:release-notes'`).Scan(&notes); err != nil || notes != `["SKILL.md only (schema 1 inventory)"]` {
		t.Fatalf("notes=%q err=%v", notes, err)
	}
	if _, err := Import(c, file); err != nil {
		t.Fatal(err)
	}
	var versions int
	if err := c.DB().QueryRow(`SELECT COUNT(*) FROM catalog_versions`).Scan(&versions); err != nil || versions != 1 {
		t.Fatalf("versions=%d err=%v", versions, err)
	}
}

func TestImportRejectsUnknownSchema(t *testing.T) {
	file := filepath.Join(t.TempDir(), "inventory.json")
	writeFixture(t, file, `{"schema":"other/9","items":[]}`, 0o644)
	if _, err := Import(testCatalog(t), file); err == nil {
		t.Fatal("unknown schema accepted")
	}
}
