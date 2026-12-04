package catalog

import (
	"errors"
	"testing"
)

func TestCatalogQueriesShowDiskAndBranchItems(t *testing.T) {
	c := open(t)
	scan, err := c.AddSource(Source{Kind: "scan", Label: "this machine"})
	if err != nil {
		t.Fatal(err)
	}
	branch, err := c.AddSource(Source{Kind: "branch", Label: "codex-skills@all"})
	if err != nil {
		t.Fatal(err)
	}
	global, err := c.PutWorkspace(Workspace{Name: "Global"})
	if err != nil {
		t.Fatal(err)
	}
	app, err := c.PutWorkspace(Workspace{Path: "/work/example-app", Remote: "github.com/example-org/example-app", Name: "example-app"})
	if err != nil {
		t.Fatal(err)
	}
	mine, err := c.PutVersion(NewVersion{Key: "skill:release-notes", Kind: "skill", Name: "release-notes", Tools: []string{"Claude", "Codex"}, Files: []File{{Path: "SKILL.md", Content: []byte("mine\n")}}, Origin: Origin{SourceID: scan, Path: "/home/skills/release-notes/SKILL.md", Workspace: "global"}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.PutVersion(NewVersion{Key: "skill:branch-only", Kind: "skill", Name: "branch-only", Tools: []string{"Codex"}, Files: []File{{Path: "SKILL.md", Content: []byte("branch\n")}}, Origin: Origin{SourceID: branch, Path: "codex-skills@all:branch-only/SKILL.md", Workspace: "global"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.ReplaceFindings(scan, []Finding{{Path: "/home/skills/release-notes/SKILL.md", WorkspaceID: global, Kind: "skill", Name: "release-notes", ItemID: mine.ItemID, VersionID: mine.VersionID}, {Path: "/home/settings.json", WorkspaceID: global, Kind: "hook", Name: "settings.json", Reason: "hook config file"}, {Path: "/work/example-app/skills/scratch/SKILL.md", WorkspaceID: app, Kind: "skill", Name: "scratch", Reason: "not loaded"}}); err != nil {
		t.Fatal(err)
	}
	workspaces, err := c.Workspaces()
	if err != nil || len(workspaces) != 2 || !workspaces[0].Global || workspaces[0].Counts["skill"] != 2 {
		t.Fatalf("workspaces=%+v err=%v", workspaces, err)
	}
	globalItems, err := c.WorkspaceItems(global)
	if err != nil || len(globalItems) != 3 {
		t.Fatalf("global items=%+v err=%v", globalItems, err)
	}
	states := map[string]string{}
	for _, item := range globalItems {
		states[item.Name] = item.State
	}
	if states["release-notes"] != "unmanaged" || states["branch-only"] != "found_here" || states["settings.json"] != "not_ingested" {
		t.Fatalf("states=%v", states)
	}
	filtered, err := c.Items(ItemFilter{Tool: "Codex", SourceID: branch})
	if err != nil || len(filtered) != 1 || filtered[0].Name != "branch-only" {
		t.Fatalf("filtered=%+v err=%v", filtered, err)
	}
	detail, err := c.Item(mine.ItemID)
	if err != nil || len(detail.Versions) != 1 || len(detail.FoundIn) != 1 || detail.FoundIn[0].State != "unmanaged" {
		t.Fatalf("detail=%+v err=%v", detail, err)
	}
	body, absent, err := c.Blob(detail.Versions[0].Files[0].SHA)
	if err != nil || absent || string(body) != "mine\n" {
		t.Fatalf("blob=%q absent=%v err=%v", body, absent, err)
	}
	if _, err := c.Item(999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing item err=%v", err)
	}
}
