package catalog

import "testing"

func TestStatusCountsOnlyLocalScanFindings(t *testing.T) {
	c := open(t)
	scan, err := c.AddSource(Source{Kind: "scan", Label: "this machine"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := c.AddSource(Source{Kind: "import", Label: "teammate@teammate-laptop"})
	if err != nil {
		t.Fatal(err)
	}
	ref, err := c.PutVersion(NewVersion{Key: "skill:a", Kind: "skill", Name: "a", Files: []File{{Path: "SKILL.md", Content: []byte("a")}}, Origin: Origin{SourceID: scan, Path: "/a"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.ReplaceFindings(scan, []Finding{{Path: "/a", Name: "a", ItemID: ref.ItemID, VersionID: ref.VersionID}, {Path: "/b", Name: "b", Reason: "hook config file"}, {Path: "/c", Name: "c", Builtin: "Codex"}}); err != nil {
		t.Fatal(err)
	}
	if err := c.ReplaceFindings(other, []Finding{{Path: "~/x", Name: "x", Reason: "no content in the inventory"}}); err != nil {
		t.Fatal(err)
	}
	status, err := c.Status()
	if err != nil {
		t.Fatal(err)
	}
	if status.States["unmanaged"] != 1 || status.States["builtin"] != 1 || status.States["not_ingested"] != 1 || status.Reasons["hook config file"] != 1 || status.Unaccounted != 0 || len(status.Sources) != 2 {
		t.Fatalf("status=%+v", status)
	}
}
