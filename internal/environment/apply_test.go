package environment

import (
	"os"
	"path/filepath"
	"testing"

	"appraisal/internal/api"
)

func outsideWithPrecious(t *testing.T, sub string) (string, string) {
	t.Helper()
	outside := t.TempDir()
	precious := filepath.Join(outside, sub, "precious")
	if err := os.MkdirAll(filepath.Dir(precious), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(precious, []byte("keep me\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return outside, precious
}

func TestApplyNeverChangesPathsUnderALinkedFolder(t *testing.T) {
	cases := []struct {
		name string
		op   func(link string) op
		sub  string
	}{
		{"write", func(link string) op {
			return op{Kind: "write", Path: filepath.Join(link, "SKILL.md"), Content: []byte("x"), Mode: 0o644}
		}, "SKILL.md"},
		{"replace", func(link string) op {
			return op{Kind: "replace", Path: filepath.Join(link, "SKILL.md"), Content: []byte("x"), Mode: 0o644}
		}, "SKILL.md"},
		{"link", func(link string) op { return op{Kind: "link", Path: filepath.Join(link, "SKILL.md"), Link: "x"} }, "SKILL.md"},
		{"remove_tree", func(link string) op { return op{Kind: "remove_tree", Path: filepath.Join(link, "scripts")} }, "scripts"},
		{"remove", func(link string) op { return op{Kind: "remove", Path: filepath.Join(link, "scripts", "precious")} }, "scripts"},
		{"rmdir", func(link string) op { return op{Kind: "rmdir", Path: filepath.Join(link, "empty")} }, "scripts"},
		{"mkdir", func(link string) op { return op{Kind: "mkdir", Path: filepath.Join(link, "new")} }, "scripts"},
		{"linked grandparent", func(link string) op {
			return op{Kind: "remove_tree", Path: filepath.Join(link, "scripts", "inner")}
		}, "scripts/inner"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			outside, precious := outsideWithPrecious(t, tc.sub)
			os.Mkdir(filepath.Join(outside, "empty"), 0o755)
			link := filepath.Join(f.homes.Claude, "skills", "release-notes")
			if err := os.Symlink(outside, link); err != nil {
				t.Fatal(err)
			}
			before := tree(t, outside)
			_, err := f.env.apply(&plan{action: "test", ops: []op{tc.op(link)}}, api.ActionRequest{}, api.ActionResult{})
			if err == nil {
				t.Fatal("change under a linked folder applied")
			}
			sameTree(t, "outside", before, tree(t, outside))
			if _, err := os.Stat(precious); err != nil {
				t.Fatalf("outside file lost: %v", err)
			}
			runs, _ := f.env.Backups.List()
			for _, r := range runs {
				if !r.Finished && r.RestoredBy != "abort" {
					t.Fatalf("run %s left unfinished: %+v", r.ID, r)
				}
			}
		})
	}
}

func TestApplyRemovesALinkedTargetAsTheLinkOnly(t *testing.T) {
	for _, kind := range []string{"remove_tree", "remove", "write"} {
		t.Run(kind, func(t *testing.T) {
			f := newFixture(t)
			outside, precious := outsideWithPrecious(t, "scripts")
			link := filepath.Join(f.homes.Claude, "skills", "release-notes")
			if err := os.Symlink(outside, link); err != nil {
				t.Fatal(err)
			}
			o := op{Kind: kind, Path: link, Content: []byte("x"), Mode: 0o644}
			if _, err := f.env.apply(&plan{action: "test", ops: []op{o}}, api.ActionRequest{}, api.ActionResult{}); err != nil {
				t.Fatal(err)
			}
			if info, err := os.Lstat(link); kind != "write" && err == nil || kind == "write" && (err != nil || !info.Mode().IsRegular()) {
				t.Fatalf("%s left %v, %v", link, info, err)
			}
			if _, err := os.Stat(precious); err != nil {
				t.Fatalf("link target touched: %v", err)
			}
		})
	}
}
