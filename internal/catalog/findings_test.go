package catalog

import "testing"

func TestReplaceFindingsAndBindings(t *testing.T) {
	c := open(t)
	scan, _ := c.AddSource(Source{Kind: "scan", Label: "this machine"})
	branch, _ := c.AddSource(Source{Kind: "branch", Label: "rules@all"})
	ref, err := c.PutVersion(NewVersion{Key: "hook:guard.sh", Kind: "hook", Name: "guard.sh", Files: []File{{Path: "guard.sh", Content: []byte("x")}}, Origin: Origin{SourceID: scan, Path: "/guard.sh"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.ReplaceFindings(scan, []Finding{{Path: "/guard.sh", Kind: "hook", Name: "guard.sh", ItemID: ref.ItemID, VersionID: ref.VersionID}, {Path: "/settings.json", Kind: "hook", Name: "settings.json", Reason: "hook config file"}}); err != nil {
		t.Fatal(err)
	}
	if err := c.ReplaceFindings(branch, []Finding{{Path: "README.md", Kind: "file", Name: "README.md", Reason: "not a skill"}}); err != nil {
		t.Fatal(err)
	}
	if err := c.ReplaceFindings(scan, []Finding{{Path: "/guard.sh", Kind: "hook", Name: "guard.sh", ItemID: ref.ItemID, VersionID: ref.VersionID}}); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := c.db.QueryRow(`SELECT COUNT(*) FROM catalog_findings`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("findings=%d err=%v", n, err)
	}
	if err := c.ReplaceFindings(scan, []Finding{{Path: "/z", Name: "z"}}); err == nil {
		t.Fatal("accepted finding without an outcome")
	}
	if err := c.ReplaceFindings(999, []Finding{{Path: "/z", Name: "z", Reason: "x"}}); err == nil {
		t.Fatal("accepted unknown source")
	}
	binding := HookBinding{ItemID: ref.ItemID, Tool: "Claude", Workspace: "global", Config: "/settings.json", Event: "PreToolUse", Matcher: "Bash", Entry: `{"command":"/guard.sh"}`}
	if err := c.ReplaceHookBindings(scan, []HookBinding{binding, binding}); err != nil {
		t.Fatal(err)
	}
	if err := c.ReplaceHookBindings(scan, []HookBinding{binding}); err != nil {
		t.Fatal(err)
	}
	if err := c.db.QueryRow(`SELECT COUNT(*) FROM catalog_hook_bindings`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("bindings=%d err=%v", n, err)
	}
}
