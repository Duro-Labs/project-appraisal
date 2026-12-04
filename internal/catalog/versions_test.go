package catalog

import (
	"bytes"
	"strings"
	"testing"
)

func TestAbsentBlobIsFilledByMatchingContent(t *testing.T) {
	c := open(t)
	imported, _ := c.AddSource(Source{Kind: "import", Label: "teammate"})
	local, _ := c.AddSource(Source{Kind: "scan", Label: "this machine"})
	content := bytes.Repeat([]byte("x"), 10)
	key := "skill:big"
	missing, err := c.PutVersion(NewVersion{Key: key, Kind: "skill", Name: "big", Notes: []string{"content not carried"}, Files: []File{{Path: "data.bin", SHA: sha(content), Size: 10, Absent: true}}, Origin: Origin{SourceID: imported, Path: "~/x"}})
	if err != nil {
		t.Fatal(err)
	}
	present, err := c.PutVersion(NewVersion{Key: key, Kind: "skill", Name: "big", Files: []File{{Path: "data.bin", Content: content}}, Origin: Origin{SourceID: local, Path: "/x"}})
	if err != nil || present.VersionID != missing.VersionID {
		t.Fatalf("versions: missing=%+v present=%+v err=%v", missing, present, err)
	}
	var absent, size int
	if err := c.db.QueryRow(`SELECT absent, length(content) FROM catalog_blobs WHERE sha=?`, sha(content)).Scan(&absent, &size); err != nil || absent != 0 || size != 10 {
		t.Fatalf("blob absent=%d length=%d err=%v", absent, size, err)
	}
	var notes string
	if err := c.db.QueryRow(`SELECT notes FROM catalog_versions WHERE id=?`, missing.VersionID).Scan(&notes); err != nil || notes != `["content not carried"]` {
		t.Fatalf("notes=%q err=%v", notes, err)
	}
}

func TestVersionRejectsInvalidDeclaredSHA(t *testing.T) {
	c := open(t)
	src, _ := c.AddSource(Source{Kind: "import", Label: "teammate"})
	for _, f := range []File{
		{Path: "x", Content: []byte("a"), SHA: sha([]byte("b"))},
		{Path: "x", Absent: true},
		{Path: "x", Absent: true, SHA: strings.Repeat("z", 64)},
	} {
		if _, err := c.PutVersion(NewVersion{Key: "rule:x", Kind: "rule", Name: "x", Files: []File{f}, Origin: Origin{SourceID: src, Path: "x"}}); err == nil {
			t.Fatalf("accepted invalid file %+v", f)
		}
	}
}

func TestDigestMatchesStoredVersionRegardlessOfFileOrder(t *testing.T) {
	c := open(t)
	src, _ := c.AddSource(Source{Kind: "scan", Label: "this machine"})
	files := []File{{Path: "b", Content: []byte("2")}, {Path: "a", Mode: 0o755, Content: []byte("1")}}
	if Digest(files) != Digest([]File{files[1], files[0]}) {
		t.Fatal("digest depends on file order")
	}
	ref, err := c.PutVersion(NewVersion{Key: "skill:d", Kind: "skill", Name: "d", Files: files, Origin: Origin{SourceID: src, Path: "/d"}})
	if err != nil {
		t.Fatal(err)
	}
	var stored string
	if err := c.db.QueryRow(`SELECT digest FROM catalog_versions WHERE id=?`, ref.VersionID).Scan(&stored); err != nil || stored != Digest(files) {
		t.Fatalf("digest=%q err=%v", stored, err)
	}
}

func TestPutVersionDeduplicatesContentAndKeepsOrigins(t *testing.T) {
	c := open(t)
	mine, _ := c.AddSource(Source{Kind: "scan", Label: "this machine"})
	teammate, _ := c.AddSource(Source{Kind: "import", Label: "teammate"})
	plugin := []File{{Path: "SKILL.md", Mode: 0o644, Content: []byte("brainstorm")}, {Path: "refs/a.md", Mode: 0o644, Content: []byte("a")}}
	forked := []File{{Path: "SKILL.md", Mode: 0o644, Content: []byte("brainstorm, em português")}, {Path: "refs/a.md", Mode: 0o644, Content: []byte("a")}}
	key := ItemKey("skill", "brainstorming", Scope{Global: true})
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
		t.Fatal("a change of executable bit is a new version")
	}
}

func TestPutVersionIgnoresNonExecutableModeBits(t *testing.T) {
	c := open(t)
	src, _ := c.AddSource(Source{Kind: "scan", Label: "this machine"})
	key := ItemKey("skill", "x", Scope{Global: true})
	put := func(mode uint32, path string) Ref {
		ref, err := c.PutVersion(NewVersion{Key: key, Kind: "skill", Name: "x", Files: []File{{Path: "SKILL.md", Mode: mode, Content: []byte("x")}}, Origin: Origin{SourceID: src, Path: path}})
		if err != nil {
			t.Fatal(err)
		}
		return ref
	}
	plain := put(0o644, "/a")
	if groupWritable := put(0o664, "/b"); groupWritable.NewVersion || groupWritable.VersionID != plain.VersionID {
		t.Fatalf("0o664 vs 0o644 must be one version: %+v", groupWritable)
	}
	var stored uint32
	c.db.QueryRow(`SELECT mode FROM catalog_version_files WHERE version_id=?`, plain.VersionID).Scan(&stored)
	if stored != 0o644 {
		t.Fatalf("stored mode = %o, want the raw 644", stored)
	}
	if exec := put(0o755, "/c"); !exec.NewVersion {
		t.Fatal("0o755 vs 0o644 must be two versions")
	}
}

func TestPutVersionStoresRedactionsAsPartOfTheVersion(t *testing.T) {
	c := open(t)
	src, _ := c.AddSource(Source{Kind: "scan", Label: "this machine"})
	key := ItemKey("rule", "AGENTS.md", Scope{Global: true})
	put := func(redacted []string, path string) Ref {
		ref, err := c.PutVersion(NewVersion{Key: key, Kind: "rule", Name: "AGENTS.md", Files: []File{{Path: "AGENTS.md", Mode: 0o644, Content: []byte("[REDACTED]"), Redacted: redacted}}, Origin: Origin{SourceID: src, Path: path}})
		if err != nil {
			t.Fatal(err)
		}
		return ref
	}
	clean := put(nil, "/a")
	redacted := put([]string{"github-token", "aws-key"}, "/b")
	if !redacted.NewVersion {
		t.Fatal("redacted content must be its own version")
	}
	if again := put([]string{"aws-key", "github-token"}, "/c"); again.NewVersion || again.VersionID != redacted.VersionID {
		t.Fatalf("rule order must not change the version: %+v", again)
	}
	var got string
	c.db.QueryRow(`SELECT redacted FROM catalog_version_files WHERE version_id=?`, redacted.VersionID).Scan(&got)
	if got != `["aws-key","github-token"]` {
		t.Fatalf("redacted = %s", got)
	}
	c.db.QueryRow(`SELECT redacted FROM catalog_version_files WHERE version_id=?`, clean.VersionID).Scan(&got)
	if got != `[]` {
		t.Fatalf("clean redacted = %s", got)
	}
}

func TestPutVersionRejectsBadInput(t *testing.T) {
	c := open(t)
	src, _ := c.AddSource(Source{Kind: "scan", Label: "this machine"})
	file := File{Path: "SKILL.md", Mode: 0o644, Content: []byte("x")}
	for _, tc := range []struct {
		name, want string
		v          NewVersion
	}{
		{"no files", "files", NewVersion{Key: "skill:x", Origin: Origin{SourceID: src}}},
		{"no source", "source", NewVersion{Key: "skill:x", Files: []File{file}}},
		{"duplicate path", "duplicate", NewVersion{Key: "skill:x", Files: []File{file, file}, Origin: Origin{SourceID: src}}},
		{"unknown source", "FOREIGN KEY", NewVersion{Key: "skill:x", Files: []File{file}, Origin: Origin{SourceID: src + 99}}},
	} {
		if _, err := c.PutVersion(tc.v); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want it to mention %q", tc.name, err, tc.want)
		}
	}
}

func TestPutVersionTreatsALinkAsADifferentVersion(t *testing.T) {
	c := open(t)
	src, _ := c.AddSource(Source{Kind: "scan", Label: "this machine"})
	key := ItemKey("skill", "api", Scope{Global: true})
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
	remote := "github.com/example-org/team-os"
	if got := ItemKey("skill", "payments", Scope{Remote: remote, WorkspaceKey: remote, RelPath: ".claude/skills/payments/SKILL.md"}); got != "repo:"+remote+":skills/payments/SKILL.md" {
		t.Fatal(got)
	}
	if got := ItemKey("rule", "ts.mdc", Scope{Global: true}); got != "rule:ts.mdc" {
		t.Fatal(got)
	}
}

func TestItemKeyKeepsGlobalItemsByNameInsideARepo(t *testing.T) {
	got := ItemKey("skill", "review", Scope{Global: true, Remote: "github.com/me/codex-skills", WorkspaceKey: "github.com/me/codex-skills", RelPath: "review/SKILL.md"})
	if got != "skill:review" {
		t.Fatal(got)
	}
}

func TestItemKeySeparatesRemotelessProjectFromGlobal(t *testing.T) {
	project := ItemKey("rule", "AGENTS.md", Scope{WorkspaceKey: WorkspaceKey("/w/notes", ""), RelPath: "AGENTS.md"})
	if project != "path:/w/notes:AGENTS.md" || project == ItemKey("rule", "AGENTS.md", Scope{Global: true}) {
		t.Fatal(project)
	}
}

func TestItemKeyIgnoresTheToolFolder(t *testing.T) {
	remote := "github.com/a/b"
	claude := ItemKey("skill", "x", Scope{Remote: remote, WorkspaceKey: remote, RelPath: ".claude/skills/x/SKILL.md"})
	cursor := ItemKey("skill", "x", Scope{Remote: remote, WorkspaceKey: remote, RelPath: ".cursor/skills/x/SKILL.md"})
	if claude != cursor || claude != "repo:"+remote+":skills/x/SKILL.md" {
		t.Fatalf("%s != %s", claude, cursor)
	}
}

func TestItemKeySeparatesNestedCursorRules(t *testing.T) {
	a := ItemKey("rule", "RULE.md", Scope{WorkspaceKey: WorkspaceKey("/w/one", ""), RelPath: ".cursor/rules/a/RULE.md"})
	b := ItemKey("rule", "RULE.md", Scope{WorkspaceKey: WorkspaceKey("/w/two", ""), RelPath: ".cursor/rules/b/RULE.md"})
	sameProject := ItemKey("rule", "RULE.md", Scope{WorkspaceKey: WorkspaceKey("/w/one", ""), RelPath: ".cursor/rules/b/RULE.md"})
	if a == b || a == sameProject || a != "path:/w/one:rules/a/RULE.md" {
		t.Fatalf("a=%s b=%s same=%s", a, b, sameProject)
	}
}

func TestItemKeyIsEmptyForAProjectWithoutWorkspace(t *testing.T) {
	if got := ItemKey("rule", "AGENTS.md", Scope{RelPath: "AGENTS.md"}); got != "" {
		t.Fatal(got)
	}
}

func TestPutVersionRejectsEmptyKey(t *testing.T) {
	c := open(t)
	src, _ := c.AddSource(Source{Kind: "scan", Label: "this machine"})
	_, err := c.PutVersion(NewVersion{Kind: "rule", Name: "AGENTS.md", Files: []File{{Path: "AGENTS.md", Mode: 0o644, Content: []byte("x")}}, Origin: Origin{SourceID: src, Path: "/a"}})
	if err == nil || !strings.Contains(err.Error(), "key") {
		t.Fatalf("err = %v, want an empty-key error", err)
	}
}

func TestPutVersionFailsOnCorruptStoredTools(t *testing.T) {
	c := open(t)
	src, _ := c.AddSource(Source{Kind: "scan", Label: "this machine"})
	key := ItemKey("skill", "x", Scope{Global: true})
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
