package environment

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"appraisal/internal/api"
	"appraisal/internal/catalog"
	"appraisal/internal/envfs"
	"appraisal/internal/locations"
)

func (f *fixture) editedSkill() (catalog.Ref, string, map[string]string) {
	f.t.Helper()
	ref := f.skill("release-notes", releaseNotesFiles()...)
	f.ok(f.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID, Tools: []string{"Claude"}}))
	skillMD := filepath.Join(f.homes.Claude, "skills", "release-notes", "SKILL.md")
	if err := os.WriteFile(skillMD, []byte("# edited by hand\n"), 0o644); err != nil {
		f.t.Fatal(err)
	}
	return ref, skillMD, tree(f.t, f.home)
}

func TestDeactivatingADriftedFileIsRefused(t *testing.T) {
	f := newFixture(t)
	ref, skillMD, edited := f.editedSkill()
	res, err := f.env.Deactivate(api.ActionRequest{Action: api.ActionDeactivate, ItemID: ref.ItemID, WorkspaceID: f.global})
	if err != nil || res.Refused != skillMD+" "+driftRefusal {
		t.Fatalf("refused %q, err %v", res.Refused, err)
	}
	sameTree(t, "after refused deactivate", edited, tree(t, f.home))
	if p, _ := f.c.Placement(ref.ItemID, f.global); p.State != "active" {
		t.Fatalf("placement %+v", p)
	}
}

func TestDeactivatingAReplacedProjectedFolderIsRefused(t *testing.T) {
	f := newFixture(t)
	ref := f.skill("release-notes", releaseNotesFiles()...)
	f.ok(f.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID, Tools: []string{"Claude"}}))
	dir := filepath.Join(f.homes.Claude, "skills", "release-notes", "scripts")
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	before := tree(t, f.home)
	res, err := f.env.Deactivate(api.ActionRequest{Action: api.ActionDeactivate, ItemID: ref.ItemID, WorkspaceID: f.global})
	if err != nil || res.Refused != dir+" "+driftRefusal {
		t.Fatalf("refusal %q, err %v", res.Refused, err)
	}
	sameTree(t, "after refusal", before, tree(t, f.home))
}

func TestActivatingANewVersionOverADriftedFileIsRefused(t *testing.T) {
	f := newFixture(t)
	_, skillMD, edited := f.editedSkill()
	files := releaseNotesFiles()
	files[0].Content = []byte("---\ndescription: Draft release notes\n---\n# Release notes v2\n")
	v2 := f.skill("release-notes", files...)
	res, err := f.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: v2.ItemID, VersionID: v2.VersionID})
	if err != nil || !strings.Contains(res.Refused, skillMD+" "+driftRefusal) {
		t.Fatalf("refused %q, err %v", res.Refused, err)
	}
	sameTree(t, "after refused activate", edited, tree(t, f.home))
}

func TestOverwriteDriftRemovesAndReplacesWithABackup(t *testing.T) {
	f := newFixture(t)
	ref, skillMD, _ := f.editedSkill()
	files := releaseNotesFiles()
	files[0].Content = []byte("# Release notes v2\n")
	v2 := f.skill("release-notes", files...)
	res := f.ok(f.env.activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID, VersionID: v2.VersionID}, options{overwriteDrift: true}))
	if !hasChange(res, "replace", skillMD, "drifted: overwritten, backed up") {
		t.Fatalf("changes %+v", res.Changes)
	}
	if body, _ := os.ReadFile(skillMD); string(body) != "# Release notes v2\n" {
		t.Fatalf("SKILL.md = %q", body)
	}
	os.WriteFile(skillMD, []byte("# edited again\n"), 0o644)
	res = f.ok(f.env.deactivate(api.ActionRequest{Action: api.ActionDeactivate, ItemID: ref.ItemID, WorkspaceID: f.global}, options{overwriteDrift: true}))
	if !hasChange(res, "remove", skillMD, "drifted: backed up") {
		t.Fatalf("changes %+v", res.Changes)
	}
	if _, err := os.Lstat(skillMD); !os.IsNotExist(err) {
		t.Fatalf("SKILL.md left: %v", err)
	}
}

func hasChange(res api.ActionResult, op, path, detail string) bool {
	for _, ch := range res.Changes {
		if ch.Op == op && ch.Path == path && ch.Detail == detail {
			return true
		}
	}
	return false
}

func TestValidName(t *testing.T) {
	for _, name := range []string{"release-notes", "lint_rules", "notes.v2", "café"} {
		if !validName(name) {
			t.Errorf("%q rejected", name)
		}
	}
	for _, name := range []string{"", ".hidden", "a/b", `a\b`, "a..b", "two\nlines", "tab\there", "bell\x07", "del\x7f", "glob*", "what?", "[set]", "a]b", "!negate", "#comment"} {
		if validName(name) {
			t.Errorf("%q accepted", name)
		}
	}
	f := newFixture(t)
	ref := f.skill("release*notes", catalog.File{Path: "SKILL.md", Mode: 0o644, Content: []byte("# r\n")})
	res, err := f.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID})
	if err != nil || !strings.Contains(res.Refused, "name") {
		t.Fatalf("refused %q, err %v", res.Refused, err)
	}
}

func TestUnterminatedExcludeBlockFailsTheAction(t *testing.T) {
	f := newFixture(t)
	repo, _ := repoWithWorktree(t)
	exclude := filepath.Join(repo, ".git", "info", "exclude")
	body, _ := os.ReadFile(exclude)
	body = append(body, []byte(envfs.BlockStart+"\n/.claude/skills/old/\n")...)
	os.WriteFile(exclude, body, 0o644)
	before := tree(t, repo)
	ws := f.project(repo)
	ref := f.skill("release-notes", releaseNotesFiles()...)
	_, err := f.env.Activate(api.ActionRequest{Action: api.ActionAddToProject, ItemID: ref.ItemID, WorkspaceID: ws, Tools: []string{"Claude"}})
	if err == nil || !strings.Contains(err.Error(), "unterminated managed block") {
		t.Fatalf("err %v", err)
	}
	sameTree(t, "repo", before, tree(t, repo))
	if runs, _ := f.env.Backups.List(); len(runs) != 0 {
		t.Fatalf("the plan should fail before any backup run: %+v", runs)
	}
	if after, _ := os.ReadFile(exclude); !bytes.Equal(after, body) {
		t.Fatalf("exclude changed:\n%s", after)
	}
}

func TestManifestRowOfAnUnknownLocationIsRefused(t *testing.T) {
	f := newFixture(t)
	ref := f.skill("release-notes", releaseNotesFiles()...)
	f.ok(f.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID, Tools: []string{"Claude"}}))
	active := tree(t, f.home)
	f.env.Table = locations.Table{Locations: testTable.Locations[1:]}
	res, err := f.env.Deactivate(api.ActionRequest{Action: api.ActionDeactivate, ItemID: ref.ItemID, WorkspaceID: f.global})
	if err != nil || res.Refused != "location claude not in the location table" {
		t.Fatalf("refused %q, err %v", res.Refused, err)
	}
	sameTree(t, "after refusal", active, tree(t, f.home))
}

func TestFailureAfterReplacingAnUnmanagedFileRestoresItsBytesAndMode(t *testing.T) {
	f := newFixture(t)
	skillMD := filepath.Join(f.homes.Claude, "skills", "release-notes", "SKILL.md")
	os.MkdirAll(filepath.Dir(skillMD), 0o755)
	os.WriteFile(skillMD, []byte("# hand-made copy\n"), 0o600)
	before := tree(t, f.home)
	ref := f.skill("release-notes", releaseNotesFiles()...)
	replaced := false
	f.env.opHook = func(i int, o op) error {
		if o.Kind == "replace" && o.Path == skillMD {
			replaced = true
		} else if replaced {
			return os.ErrPermission
		}
		return nil
	}
	if _, err := f.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID, Tools: []string{"Claude"}}); err == nil {
		t.Fatal("no error")
	}
	if !replaced {
		t.Fatal("the replace op never ran")
	}
	sameTree(t, "after rollback", before, tree(t, f.home))
	info, _ := os.Stat(skillMD)
	if body, _ := os.ReadFile(skillMD); string(body) != "# hand-made copy\n" || info.Mode().Perm() != 0o600 {
		t.Fatalf("SKILL.md = %q mode %o", body, info.Mode().Perm())
	}
}
