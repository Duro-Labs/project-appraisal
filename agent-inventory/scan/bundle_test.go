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
