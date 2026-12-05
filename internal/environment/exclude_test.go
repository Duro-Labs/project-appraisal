package environment

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"appraisal/internal/api"
	"appraisal/internal/catalog"
)

func (h *pluginHome) globalPlugin(id string) int64 {
	h.t.Helper()
	item := h.pluginItem(id)
	h.ok(h.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: item}))
	return item
}

func (h *pluginHome) globalSkill(name string) int64 {
	h.t.Helper()
	ref := h.skill(name, catalog.File{Path: "SKILL.md", Mode: 0o644, Content: []byte("---\ndescription: fixture\n---\n# " + name + "\n")})
	h.ok(h.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: ref.ItemID, Tools: []string{"Claude"}}))
	return ref.ItemID
}

func local(dir string) string { return filepath.Join(dir, ".claude", "settings.local.json") }

func TestExcludePluginWritesFalseInEveryWorktreeAndUndoes(t *testing.T) {
	h := newPluginHome(t, fixturePlugin)
	item := h.globalPlugin(fixturePlugin)
	repo, worktree := repoWithWorktree(t)
	ws := h.project(repo, worktree)
	os.MkdirAll(filepath.Join(repo, ".claude"), 0o755)
	original := "{\n  \"permissions\": {\n    \"allow\": [\"Bash(ls)\"]\n  }\n}\n"
	mustWrite(t, local(repo), original, 0o644)
	globalBefore := read(t, h.settings)
	h.ok(h.env.Exclude(api.ActionRequest{Action: api.ActionExclude, ItemID: item, WorkspaceID: ws}))
	for _, dir := range []string{repo, worktree} {
		if got := read(t, local(dir)); !strings.Contains(got, `"`+fixturePlugin+`": false`) {
			t.Fatalf("%s:\n%s", local(dir), got)
		}
	}
	if read(t, h.settings) != globalBefore {
		t.Fatal("exclusion touched Global settings")
	}
	x, err := h.c.Exclusion(item, ws)
	if err != nil || x.State != "active" || len(x.Tools) != 1 {
		t.Fatalf("exclusion %+v %v", x, err)
	}
	h.ok(h.env.Unexclude(api.ActionRequest{Action: api.ActionUnexclude, ItemID: item, WorkspaceID: ws}))
	if got := read(t, local(repo)); got != original {
		t.Fatalf("unexclude left:\n%s", got)
	}
	if exists(filepath.Join(worktree, ".claude")) {
		t.Fatal("created .claude left in the worktree")
	}
	if x, _ := h.c.Exclusion(item, ws); x.State != "inactive" {
		t.Fatalf("state %q", x.State)
	}
}

func TestExcludeSkillWritesSkillOverride(t *testing.T) {
	h := newPluginHome(t)
	item := h.globalSkill("release-notes")
	repo, _ := repoWithWorktree(t)
	ws := h.project(repo)
	h.ok(h.env.Exclude(api.ActionRequest{Action: api.ActionExclude, ItemID: item, WorkspaceID: ws}))
	if got := read(t, local(repo)); got != "{\n  \"skillOverrides\": {\n    \"release-notes\": \"off\"\n  }\n}\n" {
		t.Fatalf("%s", got)
	}
}

func TestExcludeSkillRefusesNameClashWithProjectSkill(t *testing.T) {
	h := newPluginHome(t)
	item := h.globalSkill("release-notes")
	repo, _ := repoWithWorktree(t)
	os.MkdirAll(filepath.Join(repo, ".claude", "skills", "release-notes"), 0o755)
	ws := h.project(repo)
	res, _ := h.env.Exclude(api.ActionRequest{Action: api.ActionExclude, ItemID: item, WorkspaceID: ws, DryRun: true})
	if !strings.Contains(res.Refused, "has its own skill release-notes") || len(res.Changes) != 0 {
		t.Fatalf("%+v", res)
	}
}

func (h *pluginHome) globalRule(name string, files ...string) int64 {
	h.t.Helper()
	ref, err := h.c.PutVersion(catalog.NewVersion{Key: "rule:" + name, Kind: "rule", Name: name, Tools: []string{"Claude"},
		Files: []catalog.File{{Path: name + ".md", Mode: 0o644, Content: []byte("# " + name + "\n")}}, Origin: catalog.Origin{SourceID: h.src, Path: "/fixture/" + name}})
	if err != nil {
		h.t.Fatal(err)
	}
	var projections []catalog.Projection
	for _, f := range files {
		projections = append(projections, catalog.Projection{Path: f, Root: h.homes.Claude, Location: "claude-rules", Type: "file", SHA: "x", Mode: 0o644})
	}
	if _, err := h.c.SavePlacement(catalog.PlacementChange{Placement: catalog.Placement{ItemID: ref.ItemID, WorkspaceID: h.global, State: "active", VersionID: ref.VersionID, Tools: []string{"Claude"}}, Projections: projections}); err != nil {
		h.t.Fatal(err)
	}
	return ref.ItemID
}

func TestExcludeRuleWaitsForTheRuleLayout(t *testing.T) {
	h := newPluginHome(t)
	ruleFile := filepath.Join(h.homes.Claude, "rules", "behavior.md")
	item := h.globalRule("behavior", ruleFile)
	repo, _ := repoWithWorktree(t)
	ws := h.project(repo)
	res, _ := h.env.Exclude(api.ActionRequest{Action: api.ActionExclude, ItemID: item, WorkspaceID: ws, DryRun: true})
	if !strings.Contains(res.Refused, reasonRuleLayout) {
		t.Fatalf("flag off: %q", res.Refused)
	}
	ruleExcludeByFile = true
	t.Cleanup(func() { ruleExcludeByFile = false })
	h.ok(h.env.Exclude(api.ActionRequest{Action: api.ActionExclude, ItemID: item, WorkspaceID: ws}))
	if got := read(t, local(repo)); got != "{\n  \"claudeMdExcludes\": [\n    \""+ruleFile+"\"\n  ]\n}\n" {
		t.Fatalf("%s", got)
	}
	h.ok(h.env.Unexclude(api.ActionRequest{Action: api.ActionUnexclude, ItemID: item, WorkspaceID: ws}))
	shared := h.globalRule("other", filepath.Join(h.homes.Claude, "CLAUDE.md"))
	res, _ = h.env.Exclude(api.ActionRequest{Action: api.ActionExclude, ItemID: shared, WorkspaceID: ws, DryRun: true})
	if !strings.Contains(res.Refused, "Claude can only exclude whole files") {
		t.Fatalf("block rule: %q", res.Refused)
	}
}

func TestExcludeRefusesUnsupportedToolsWithoutWriting(t *testing.T) {
	h := newPluginHome(t)
	item := h.globalSkill("release-notes")
	repo, _ := repoWithWorktree(t)
	ws := h.project(repo)
	res, err := h.env.Exclude(api.ActionRequest{Action: api.ActionExclude, ItemID: item, WorkspaceID: ws, Tools: []string{"Claude", "Codex"}})
	if err != nil || !strings.Contains(res.Refused, "Codex: "+reasonCodexSkills) || len(res.Changes) != 0 || res.Run != "" {
		t.Fatalf("%+v %v", res, err)
	}
	if exists(filepath.Join(repo, ".claude")) {
		t.Fatal("a refused exclusion wrote a file")
	}
}

func TestExcludeRefusals(t *testing.T) {
	h := newPluginHome(t, fixturePlugin)
	repo, _ := repoWithWorktree(t)
	ws := h.project(repo)
	if _, err := h.env.Exclude(api.ActionRequest{Action: api.ActionExclude, ItemID: h.pluginItem(otherPlugin), WorkspaceID: h.global}); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("Global workspace: %v", err)
	}
	notGlobal := h.pluginItem(fixturePlugin)
	res, _ := h.env.Exclude(api.ActionRequest{Action: api.ActionExclude, ItemID: notGlobal, WorkspaceID: ws, DryRun: true})
	if !strings.Contains(res.Refused, "is not active in Global") {
		t.Fatalf("not Global: %q", res.Refused)
	}
	h.ok(h.env.Activate(api.ActionRequest{Action: api.ActionMakeGlobal, ItemID: notGlobal}))
	h.ok(h.env.Activate(api.ActionRequest{Action: api.ActionAddToProject, ItemID: notGlobal, WorkspaceID: ws}))
	res, _ = h.env.Exclude(api.ActionRequest{Action: api.ActionExclude, ItemID: notGlobal, WorkspaceID: ws, DryRun: true})
	if !strings.Contains(res.Refused, "deactivate it there first") {
		t.Fatalf("placed in project: %q", res.Refused)
	}
	h.ok(h.env.Deactivate(api.ActionRequest{Action: api.ActionDeactivate, ItemID: notGlobal, WorkspaceID: ws}))
	h.ok(h.env.Exclude(api.ActionRequest{Action: api.ActionExclude, ItemID: notGlobal, WorkspaceID: ws}))
	res, _ = h.env.Activate(api.ActionRequest{Action: api.ActionAddToProject, ItemID: notGlobal, WorkspaceID: ws, DryRun: true})
	if !strings.Contains(res.Refused, "is excluded from") {
		t.Fatalf("add to an excluding project: %q", res.Refused)
	}
	res, _ = h.env.Unexclude(api.ActionRequest{Action: api.ActionUnexclude, ItemID: h.pluginItem(otherPlugin), WorkspaceID: ws, DryRun: true})
	if !strings.Contains(res.Refused, "is not excluded") {
		t.Fatalf("unexclude without exclusion: %q", res.Refused)
	}
}

func TestExcludeLeavesOtherWorkspacesAlone(t *testing.T) {
	h := newPluginHome(t, fixturePlugin)
	item := h.globalPlugin(fixturePlugin)
	a, _ := repoWithWorktree(t)
	b := filepath.Join(t.TempDir(), "other-app")
	os.MkdirAll(filepath.Join(b, ".claude"), 0o755)
	mustWrite(t, local(b), "{}\n", 0o644)
	wsA := h.project(a)
	if _, err := h.c.PutWorkspace(catalog.Workspace{Path: b, Name: "other-app"}); err != nil {
		t.Fatal(err)
	}
	h.ok(h.env.Exclude(api.ActionRequest{Action: api.ActionExclude, ItemID: item, WorkspaceID: wsA}))
	if read(t, local(b)) != "{}\n" {
		t.Fatal("another workspace changed")
	}
}

func TestExclusionRestoreUndoesFilesAndRows(t *testing.T) {
	h := newPluginHome(t, fixturePlugin)
	item := h.globalPlugin(fixturePlugin)
	repo, _ := repoWithWorktree(t)
	ws := h.project(repo)
	excludeBefore := read(t, filepath.Join(repo, ".git", "info", "exclude"))
	res := h.ok(h.env.Exclude(api.ActionRequest{Action: api.ActionExclude, ItemID: item, WorkspaceID: ws}))
	h.ok(h.env.Restore(api.ActionRequest{Action: api.ActionRestoreBackup, Run: res.Run}))
	if exists(local(repo)) {
		t.Fatal("restore left settings.local.json")
	}
	if read(t, filepath.Join(repo, ".git", "info", "exclude")) != excludeBefore {
		t.Fatal("restore left the exclude line")
	}
	if _, err := h.c.Exclusion(item, ws); !errors.Is(err, catalog.ErrNotFound) {
		t.Fatalf("exclusion row after restore: %v", err)
	}
}

func TestNoExclusionPlanTouchesCodex(t *testing.T) {
	h := newPluginHome(t, fixturePlugin)
	item := h.globalPlugin(fixturePlugin)
	repo, worktree := repoWithWorktree(t)
	ws := h.project(repo, worktree)
	assertNoCodexPaths(t, h.homes.Codex, h.ok(h.env.Exclude(api.ActionRequest{Action: api.ActionExclude, ItemID: item, WorkspaceID: ws, DryRun: true})))
}
