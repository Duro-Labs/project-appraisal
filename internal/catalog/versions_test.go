package catalog

import "testing"

func TestPutVersionDeduplicatesContentAndKeepsOrigins(t *testing.T) {
	c := open(t)
	mine, _ := c.AddSource(Source{Kind: "scan", Label: "this machine"})
	teammate, _ := c.AddSource(Source{Kind: "import", Label: "teammate"})
	plugin := []File{{Path: "SKILL.md", Mode: 0o644, Content: []byte("brainstorm")}, {Path: "refs/a.md", Mode: 0o644, Content: []byte("a")}}
	forked := []File{{Path: "SKILL.md", Mode: 0o644, Content: []byte("brainstorm, em português")}, {Path: "refs/a.md", Mode: 0o644, Content: []byte("a")}}
	key := ItemKey("skill", "brainstorming", "", "")
	first, err := c.PutVersion(NewVersion{Key: key, Kind: "skill", Name: "brainstorming", Tools: []string{"Claude"}, Files: plugin,
		Origin: Origin{SourceID: mine, Path: "~/.claude/plugins/x/brainstorming/SKILL.md"}})
	if err != nil || !first.NewItem || !first.NewVersion {
		t.Fatalf("first = %+v, %v", first, err)
	}
	same, _ := c.PutVersion(NewVersion{Key: key, Kind: "skill", Name: "brainstorming", Tools: []string{"Codex"}, Files: plugin,
		Origin: Origin{SourceID: mine, Path: "/wt/copy/brainstorming/SKILL.md"}})
	if same.NewItem || same.NewVersion || same.VersionID != first.VersionID {
		t.Fatalf("identical content must reuse the version: %+v", same)
	}
	fork, _ := c.PutVersion(NewVersion{Key: key, Kind: "skill", Name: "brainstorming", Files: forked,
		Origin: Origin{SourceID: teammate, Path: "~/.claude/skills/team-os/skills/brainstorming/SKILL.md"}})
	if fork.NewItem || !fork.NewVersion || fork.ItemID != first.ItemID {
		t.Fatalf("different content must be a second version of the same item: %+v", fork)
	}
	versions, err := c.Versions(first.ItemID)
	if err != nil || len(versions) != 2 || versions[0].Origins != 2 || versions[1].Origins != 1 {
		t.Fatalf("versions = %+v, %v", versions, err)
	}
	var blobs int
	c.db.QueryRow(`SELECT COUNT(*) FROM catalog_blobs`).Scan(&blobs)
	if blobs != 3 {
		t.Fatalf("blobs = %d, want 3 (shared refs/a.md stored once)", blobs)
	}
	var tools string
	c.db.QueryRow(`SELECT tools FROM catalog_items WHERE id=?`, first.ItemID).Scan(&tools)
	if tools != `["Claude","Codex"]` {
		t.Fatalf("tools = %s", tools)
	}
	executable := []File{{Path: "SKILL.md", Mode: 0o755, Content: []byte("brainstorm")}, {Path: "refs/a.md", Mode: 0o644, Content: []byte("a")}}
	if mode, _ := c.PutVersion(NewVersion{Key: key, Kind: "skill", Name: "brainstorming", Files: executable, Origin: Origin{SourceID: mine, Path: "/x"}}); !mode.NewVersion {
		t.Fatal("a mode change is a new version")
	}
}

func TestPutVersionTreatsALinkAsADifferentVersion(t *testing.T) {
	c := open(t)
	src, _ := c.AddSource(Source{Kind: "scan", Label: "this machine"})
	key := ItemKey("skill", "api", "", "")
	target := "../../../.cursor/rules/api-documentation.mdc"
	regular := []File{{Path: "rule.mdc", Mode: 0o644, Content: []byte("docs")}}
	linked := []File{{Path: "rule.mdc", Mode: 0o644, Content: []byte("docs"), Link: target}}
	first, err := c.PutVersion(NewVersion{Key: key, Kind: "skill", Name: "api", Files: regular, Origin: Origin{SourceID: src, Path: "/a"}})
	if err != nil || !first.NewVersion {
		t.Fatalf("first = %+v, %v", first, err)
	}
	second, err := c.PutVersion(NewVersion{Key: key, Kind: "skill", Name: "api", Files: linked, Origin: Origin{SourceID: src, Path: "/b"}})
	if err != nil || !second.NewVersion || second.VersionID == first.VersionID {
		t.Fatalf("same bytes through a link must be a second version: %+v, %v", second, err)
	}
	var got string
	c.db.QueryRow(`SELECT link FROM catalog_version_files WHERE version_id=? AND path='rule.mdc'`, second.VersionID).Scan(&got)
	if got != target {
		t.Fatalf("stored link = %q, want %q", got, target)
	}
	c.db.QueryRow(`SELECT link FROM catalog_version_files WHERE version_id=? AND path='rule.mdc'`, first.VersionID).Scan(&got)
	if got != "" {
		t.Fatalf("regular file link = %q, want empty", got)
	}
	again, _ := c.PutVersion(NewVersion{Key: key, Kind: "skill", Name: "api", Files: linked, Origin: Origin{SourceID: src, Path: "/c"}})
	if again.NewVersion || again.VersionID != second.VersionID {
		t.Fatalf("identical linked content must reuse the version: %+v", again)
	}
}

func TestItemKeyPrefersRepoIdentity(t *testing.T) {
	if got := ItemKey("skill", "payments", "github.com/example-org/team-os", ".claude/skills/payments/SKILL.md"); got != "repo:github.com/example-org/team-os:.claude/skills/payments/SKILL.md" {
		t.Fatal(got)
	}
	if got := ItemKey("rule", "ts.mdc", "", ""); got != "rule:ts.mdc" {
		t.Fatal(got)
	}
}

func TestPutVersionFailsOnCorruptStoredTools(t *testing.T) {
	c := open(t)
	src, _ := c.AddSource(Source{Kind: "scan", Label: "this machine"})
	key := ItemKey("skill", "x", "", "")
	files := []File{{Path: "SKILL.md", Mode: 0o644, Content: []byte("x")}}
	if _, err := c.PutVersion(NewVersion{Key: key, Kind: "skill", Name: "x", Tools: []string{"Claude"}, Files: files, Origin: Origin{SourceID: src, Path: "/a"}}); err != nil {
		t.Fatal(err)
	}
	c.db.Exec(`UPDATE catalog_items SET tools='not json' WHERE key=?`, key)
	if _, err := c.PutVersion(NewVersion{Key: key, Kind: "skill", Name: "x", Tools: []string{"Codex"}, Files: files, Origin: Origin{SourceID: src, Path: "/b"}}); err == nil {
		t.Fatal("corrupt stored tools must fail PutVersion")
	}
	var tools string
	c.db.QueryRow(`SELECT tools FROM catalog_items WHERE key=?`, key).Scan(&tools)
	if tools != "not json" {
		t.Fatalf("tools = %q, want it left untouched", tools)
	}
}
