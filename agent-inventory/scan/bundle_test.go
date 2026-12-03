package scan

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSkillFilesListsTheWholeFolder(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ship")
	write(t, filepath.Join(dir, "SKILL.md"), "skill")
	write(t, filepath.Join(dir, "scripts", "run.sh"), "#!/bin/sh\n")
	if err := os.Chmod(filepath.Join(dir, "scripts", "run.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "node_modules", "x", "i.js"), "x")
	write(t, filepath.Join(dir, ".git", "HEAD"), "ref")
	files, err := SkillFiles(filepath.Join(dir, "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, f := range files {
		paths = append(paths, f.Path)
	}
	if strings.Join(paths, ",") != "SKILL.md,scripts/run.sh" {
		t.Fatalf("files = %v", paths)
	}
	if files[1].Mode != 0o755 || files[0].Mode != 0o600 {
		t.Fatalf("modes = %o %o", files[0].Mode, files[1].Mode)
	}
}

func TestSnapshotCarriesSkillFilesWithBinaryAsBase64(t *testing.T) {
	home := t.TempDir()
	skill := filepath.Join(home, ".claude", "skills", "pic")
	write(t, filepath.Join(skill, "SKILL.md"), "skill")
	write(t, filepath.Join(skill, "ref.md"), "token: ghp_abcdefghijklmnopqrstuvwxyz0123456789")
	if err := os.WriteFile(filepath.Join(skill, "logo.png"), []byte{0x89, 'P', 'N', 'G', 0, 1}, 0o600); err != nil {
		t.Fatal(err)
	}
	snap, err := Build(Options{Home: home, Config: Config{ClaudeHome: filepath.Join(home, ".claude")}, Content: true})
	if err != nil {
		t.Fatal(err)
	}
	if snap.Schema != "agent-inventory/2" || len(snap.Items) != 1 {
		t.Fatalf("snapshot = %+v", snap)
	}
	files := map[string]EntryFile{}
	for _, f := range snap.Items[0].Files {
		files[f.Path] = f
	}
	if png := files["logo.png"]; png.Base64 == nil || png.Content != nil || png.SHA256 == "" {
		t.Fatalf("binary file = %+v", png)
	}
	if ref := files["ref.md"]; ref.Content == nil || strings.Contains(*ref.Content, "ghp_") || len(ref.Redacted) == 0 {
		t.Fatalf("text file = %+v", ref)
	}
	if _, ok := files["SKILL.md"]; !ok {
		t.Fatalf("SKILL.md missing from files: %v", files)
	}
}

func TestSkillFilesFollowsSymlinkedSkillFolder(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "real", "SKILL.md"), "skill")
	if err := os.Symlink(filepath.Join(root, "real"), filepath.Join(root, "linked")); err != nil {
		t.Fatal(err)
	}
	files, err := SkillFiles(filepath.Join(root, "linked", "SKILL.md"))
	if err != nil || len(files) != 1 || files[0].Path != "SKILL.md" {
		t.Fatalf("files = %+v, err = %v", files, err)
	}
}

func TestSkillFilesListsLinksAndSkipsVenv(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "skill")
	write(t, filepath.Join(dir, "SKILL.md"), "skill")
	write(t, filepath.Join(dir, ".venv", "bin", "python"), "x")
	write(t, filepath.Join(dir, "venv", "x"), "x")
	write(t, filepath.Join(dir, "sub", "inner.md"), "inner")
	write(t, filepath.Join(root, "outside.mdc"), "rule body")
	for name, target := range map[string]string{"REF.md": "../outside.mdc", "sublink": "sub", "broken.md": "nowhere"} {
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	files, err := SkillFiles(filepath.Join(dir, "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]BundleFile{}
	var paths []string
	for _, f := range files {
		got[f.Path] = f
		paths = append(paths, f.Path)
	}
	if strings.Join(paths, ",") != "REF.md,SKILL.md,broken.md,sub/inner.md,sublink" {
		t.Fatalf("paths = %v", paths)
	}
	if f := got["REF.md"]; f.Link != "../outside.mdc" || f.Size != 9 || f.Mode != 0o600 {
		t.Fatalf("file link = %+v", f)
	}
	if f := got["sublink"]; f.Link != "sub" || f.Abs != "" || f.Mode != 0 {
		t.Fatalf("dir link = %+v", f)
	}
	if f := got["broken.md"]; f.Link != "nowhere" || f.Error == "" {
		t.Fatalf("broken link = %+v", f)
	}
}

func TestSnapshotReadsSymlinkedFileThroughTheLink(t *testing.T) {
	home := t.TempDir()
	skill := filepath.Join(home, ".claude", "skills", "api")
	write(t, filepath.Join(skill, "SKILL.md"), "skill")
	write(t, filepath.Join(home, "outside.mdc"), "rule body")
	if err := os.Symlink("../../../outside.mdc", filepath.Join(skill, "REFERENCE.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("missing", filepath.Join(skill, "gone.md")); err != nil {
		t.Fatal(err)
	}
	snap, err := Build(Options{Home: home, Config: Config{ClaudeHome: filepath.Join(home, ".claude")}, Content: true})
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]EntryFile{}
	for _, f := range snap.Items[0].Files {
		files[f.Path] = f
	}
	ref := files["REFERENCE.md"]
	if ref.Link != "../../../outside.mdc" || ref.Content == nil || *ref.Content != "rule body" || ref.SHA256 != Hash([]byte("rule body")) {
		t.Fatalf("linked file = %+v", ref)
	}
	if g := files["gone.md"]; g.Link != "missing" || g.Error == "" || g.Content != nil {
		t.Fatalf("broken = %+v", g)
	}
}

func TestSkillFilesKeepsWalkingPastAnUnreadableFolder(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every folder")
	}
	dir := filepath.Join(t.TempDir(), "skill")
	write(t, filepath.Join(dir, "SKILL.md"), "skill")
	write(t, filepath.Join(dir, "a.md"), "a")
	write(t, filepath.Join(dir, "locked", "secret.md"), "s")
	write(t, filepath.Join(dir, "z.md"), "z")
	locked := filepath.Join(dir, "locked")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(locked, 0o700) })
	files, err := SkillFiles(filepath.Join(dir, "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	var paths, failed []string
	for _, f := range files {
		paths = append(paths, f.Path)
		if f.Error != "" {
			failed = append(failed, f.Path)
		}
	}
	if strings.Join(paths, ",") != "SKILL.md,a.md,locked,z.md" || strings.Join(failed, ",") != "locked" {
		t.Fatalf("paths = %v, failed = %v", paths, failed)
	}
	entries := bundleEntries(filepath.Join(dir, "SKILL.md"), true)
	if len(entries) != 4 || entries[2].Error == "" || entries[0].Content == nil || entries[3].SHA256 == "" {
		t.Fatalf("entries = %+v", entries)
	}
}

func TestBundleEntriesNamesTheFolderWhenItCannotBeResolved(t *testing.T) {
	entries := bundleEntries(filepath.Join(t.TempDir(), "gone", "SKILL.md"), true)
	if len(entries) != 1 || entries[0].Path != "." || entries[0].Error == "" {
		t.Fatalf("entries = %+v", entries)
	}
}

func TestBundleEntriesHashesFilesTooLargeToCarry(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "skill")
	write(t, filepath.Join(dir, "SKILL.md"), "skill")
	big := strings.Repeat("x", MaxContent+1)
	write(t, filepath.Join(dir, "big.md"), big)
	entries := bundleEntries(filepath.Join(dir, "SKILL.md"), true)
	if e := entries[1]; e.Path != "big.md" || e.SHA256 != Hash([]byte(big)) || e.Content != nil || e.Base64 != nil {
		t.Fatalf("big = %+v", e)
	}
}
