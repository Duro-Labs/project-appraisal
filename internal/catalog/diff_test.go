package catalog

import "testing"

func TestDiffPairsTextLinesAndMarksBinaryFiles(t *testing.T) {
	c := open(t)
	src, err := c.AddSource(Source{Kind: "scan", Label: "this machine"})
	if err != nil {
		t.Fatal(err)
	}
	put := func(files ...File) Ref {
		t.Helper()
		ref, err := c.PutVersion(NewVersion{Key: "skill:d", Kind: "skill", Name: "d", Files: files, Origin: Origin{SourceID: src, Path: "/d"}})
		if err != nil {
			t.Fatal(err)
		}
		return ref
	}
	a := put(File{Path: "SKILL.md", Content: []byte("one\ntwo\nthree\n")}, File{Path: "old.md", Content: []byte("x")}, File{Path: "logo.png", Content: []byte("P\x00")})
	b := put(File{Path: "SKILL.md", Content: []byte("one\nTWO\nthree\nfour\n")}, File{Path: "new.md", Content: []byte("y")}, File{Path: "logo.png", Content: []byte("Q\x00")})
	diff, err := c.Diff(a.ItemID, a.VersionID, b.VersionID)
	if err != nil {
		t.Fatal(err)
	}
	status := map[string]string{}
	for _, file := range diff.Files {
		status[file.Path] = file.Status
		if file.Path == "logo.png" && !file.Binary {
			t.Fatal("NUL content was treated as text")
		}
		if file.Path == "SKILL.md" && (len(file.Rows) < 4 || file.Rows[0].Op != "equal" || file.Rows[1].Op != "replace" || file.Rows[1].Left != "two" || file.Rows[1].Right != "TWO" || file.Rows[3].Op != "insert") {
			t.Fatalf("text rows=%+v", file.Rows)
		}
	}
	if status["SKILL.md"] != "changed" || status["old.md"] != "removed" || status["new.md"] != "added" || status["logo.png"] != "changed" {
		t.Fatalf("statuses=%v", status)
	}
	if _, err := c.Diff(a.ItemID+1, a.VersionID, b.VersionID); err == nil {
		t.Fatal("versions from another item accepted")
	}
}
