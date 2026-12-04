package envfs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteFileSetsExactModeAndLeavesNoTempFiles(t *testing.T) {
	dir := t.TempDir()
	for name, mode := range map[string]uint32{"run.sh": 0o755, "SKILL.md": 0o644, "private.txt": 0o600} {
		path := filepath.Join(dir, name)
		if err := WriteFile(path, []byte(name), mode); err != nil {
			t.Fatal(err)
		}
		if err := WriteFile(path, []byte(name+" again"), mode); err != nil {
			t.Fatal(err)
		}
		st, err := Stat(path)
		if err != nil || st.Type != "file" || st.Mode != mode {
			t.Fatalf("%s: %+v, %v", name, st, err)
		}
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 3 {
		t.Fatalf("temp files left: %v", entries)
	}
}

func TestWriteLinkKeepsTheRawTargetAndReplacesAFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "REFERENCE.md")
	os.WriteFile(path, []byte("x"), 0o644)
	if err := WriteLink(path, "../shared/REFERENCE.md"); err != nil {
		t.Fatal(err)
	}
	st, err := Stat(path)
	if err != nil || st.Type != "link" || st.Link != "../shared/REFERENCE.md" || st.Hash != "link:../shared/REFERENCE.md" {
		t.Fatalf("%+v, %v", st, err)
	}
}

func TestCopyTreeRoundTripsATreeWithLinksAndModes(t *testing.T) {
	src := filepath.Join(t.TempDir(), "skill")
	os.MkdirAll(filepath.Join(src, "scripts"), 0o755)
	os.WriteFile(filepath.Join(src, "SKILL.md"), []byte("# s\n"), 0o644)
	os.WriteFile(filepath.Join(src, "scripts", "run.sh"), []byte("#!/bin/sh\n"), 0o755)
	os.Symlink("../elsewhere/REFERENCE.md", filepath.Join(src, "REFERENCE.md"))
	dst := filepath.Join(t.TempDir(), "copy")
	if err := CopyTree(src, dst); err != nil {
		t.Fatal(err)
	}
	a, _ := TreeHash(src)
	b, _ := TreeHash(dst)
	if a == "" || a != b {
		t.Fatalf("tree hash %q vs %q", a, b)
	}
	os.Chmod(filepath.Join(dst, "scripts", "run.sh"), 0o644)
	if c, _ := TreeHash(dst); c == a {
		t.Fatal("tree hash ignores mode")
	}
	if st, _ := Stat(filepath.Join(t.TempDir(), "none")); st.Type != "absent" || st.Hash != "" {
		t.Fatalf("absent: %+v", st)
	}
}

func TestSetBlockAddsAndRemovesOnlyItsOwnLines(t *testing.T) {
	file := filepath.Join(t.TempDir(), "info", "exclude")
	os.MkdirAll(filepath.Dir(file), 0o755)
	original := "# git ls-files --others --exclude-from=.git/info/exclude\n*.log\n"
	os.WriteFile(file, []byte(original), 0o644)
	if err := SetBlock(file, []string{"/.claude/skills/release-notes/"}); err != nil {
		t.Fatal(err)
	}
	if err := SetBlock(file, []string{"/.agents/skills/release-notes/", "/.claude/skills/release-notes/"}); err != nil {
		t.Fatal(err)
	}
	body, _ := os.ReadFile(file)
	want := original + BlockStart + "\n/.agents/skills/release-notes/\n/.claude/skills/release-notes/\n" + BlockEnd + "\n"
	if string(body) != want {
		t.Fatalf("got %q", body)
	}
	if err := SetBlock(file, nil); err != nil {
		t.Fatal(err)
	}
	if body, _ := os.ReadFile(file); string(body) != original {
		t.Fatalf("after removal %q", body)
	}
	missing := filepath.Join(t.TempDir(), "nested", "exclude")
	if err := SetBlock(missing, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatal("removing from a missing file created it")
	}
	os.WriteFile(file, []byte(BlockStart+"\n/x/\n"), 0o644)
	if err := SetBlock(file, nil); err == nil || !strings.Contains(err.Error(), BlockEnd) {
		t.Fatalf("unterminated block: %v", err)
	}
}

func TestNothingWritesThroughASymlink(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "real")
	os.Mkdir(real, 0o755)
	linkedDir := filepath.Join(root, "linked")
	os.Symlink(real, linkedDir)

	if err := WriteFile(filepath.Join(linkedDir, "a"), []byte("x"), 0o644); err == nil || !strings.Contains(err.Error(), "take over or unlink first") {
		t.Fatalf("WriteFile through linked parent: %v", err)
	}
	if err := WriteLink(filepath.Join(linkedDir, "a"), "t"); err == nil {
		t.Fatal("WriteLink through linked parent")
	}
	src := filepath.Join(root, "src")
	os.WriteFile(src, []byte("x"), 0o644)
	if err := CopyTree(src, filepath.Join(linkedDir, "a")); err == nil {
		t.Fatal("CopyTree through linked parent")
	}
	if err := SetBlock(filepath.Join(linkedDir, "sub", "exclude"), []string{"/x/"}); err == nil {
		t.Fatal("SetBlock created folders through a link")
	}
	if entries, _ := os.ReadDir(real); len(entries) != 0 {
		t.Fatalf("writes landed behind the link: %v", entries)
	}

	target := filepath.Join(root, "target.txt")
	os.WriteFile(target, []byte("keep"), 0o644)
	linkedFile := filepath.Join(real, "exclude")
	os.Symlink(target, linkedFile)
	if err := SetBlock(linkedFile, []string{"/x/"}); err == nil {
		t.Fatal("SetBlock wrote through a linked file")
	}
	if body, _ := os.ReadFile(target); string(body) != "keep" {
		t.Fatalf("link target changed: %q", body)
	}

	if err := WriteFile(linkedFile, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	if body, _ := os.ReadFile(target); string(body) != "keep" {
		t.Fatalf("WriteFile followed the link: %q", body)
	}
	if st, _ := Stat(linkedFile); st.Type != "file" {
		t.Fatalf("link not replaced: %+v", st)
	}
}

func TestCopyTreeRefusesAnExistingDestinationAndKeepsADanglingLink(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "l")
	os.Symlink("/work/missing", src)
	dst := filepath.Join(root, "copy")
	if err := CopyTree(src, dst); err != nil {
		t.Fatal(err)
	}
	if st, _ := Stat(dst); st.Type != "link" || st.Link != "/work/missing" {
		t.Fatalf("%+v", st)
	}
	if err := CopyTree(src, dst); err == nil {
		t.Fatal("copied over an existing destination")
	}
}
