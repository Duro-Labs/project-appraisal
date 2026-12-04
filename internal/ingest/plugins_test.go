package ingest

import (
	"path/filepath"
	"testing"

	"github.com/Duro-Labs/project-appraisal/agent-inventory/scan"
)

func TestScanGroupsInstalledPluginSkillsAndRecordsBindings(t *testing.T) {
	root := t.TempDir()
	claude := filepath.Join(root, ".claude")
	install := filepath.Join(claude, "plugins", "cache", "example-market", "tidy", "1.0.0")
	writeFixture(t, filepath.Join(install, ".claude-plugin", "plugin.json"), `{"name":"tidy","description":"Keep the repo tidy"}`, 0o644)
	writeFixture(t, filepath.Join(install, "skills", "sweep", "SKILL.md"), "# Sweep\n", 0o644)
	writeFixture(t, filepath.Join(install, "skills", "sort", "SKILL.md"), "# Sort\n", 0o644)
	writeFixture(t, filepath.Join(claude, "plugins", "installed_plugins.json"), `{"plugins":{"tidy@example-market":[{"scope":"user","installPath":"`+install+`"}]}}`, 0o644)
	script := filepath.Join(claude, "hooks", "guard.sh")
	writeFixture(t, script, "#!/bin/sh\n", 0o755)
	writeFixture(t, filepath.Join(claude, "settings.json"), `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"command":"`+script+`"}]}]}}`, 0o644)
	c := testCatalog(t)
	if _, err := Scan(c, LocalConfig{Host: "h", Scan: scan.Config{ClaudeHome: claude}}); err != nil {
		t.Fatal(err)
	}
	var description, tools string
	if err := c.DB().QueryRow(`SELECT description, tools FROM catalog_items WHERE key='plugin:tidy@example-market'`).Scan(&description, &tools); err != nil || description != "Keep the repo tidy" || tools != `["Claude"]` {
		t.Fatalf("plugin description=%q tools=%q err=%v", description, tools, err)
	}
	var files int
	if err := c.DB().QueryRow(`SELECT COUNT(*) FROM catalog_version_files f JOIN catalog_versions v ON v.id=f.version_id JOIN catalog_items i ON i.id=v.item_id WHERE i.key='plugin:tidy@example-market'`).Scan(&files); err != nil || files != 3 {
		t.Fatalf("plugin files=%d err=%v", files, err)
	}
	var versionID int64
	var reason string
	if err := c.DB().QueryRow(`SELECT version_id, reason FROM catalog_findings WHERE path=?`, filepath.Join(install, "skills", "sweep", "SKILL.md")).Scan(&versionID, &reason); err != nil || versionID == 0 || reason != "" {
		t.Fatalf("plugin skill finding: version=%d reason=%q err=%v", versionID, reason, err)
	}
	var tool, workspace, event, matcher string
	if err := c.DB().QueryRow(`SELECT b.tool, b.workspace, b.event, b.matcher FROM catalog_hook_bindings b JOIN catalog_items i ON i.id=b.item_id WHERE i.key='hook:guard.sh'`).Scan(&tool, &workspace, &event, &matcher); err != nil || tool != "Claude" || workspace != "global" || event != "PreToolUse" || matcher != "Bash" {
		t.Fatalf("binding=%q %q %q %q err=%v", tool, workspace, event, matcher, err)
	}
}
