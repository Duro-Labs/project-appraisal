package catalog

import (
	"fmt"
	"path/filepath"
	"sync"
	"testing"

	"appraisal/internal/store"
)

func TestConcurrentPutVersionOnTwoConnectionsBothSucceed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "appraisal.db")
	cats := make([]*Catalog, 2)
	for i := range cats {
		st, err := store.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { st.Close() })
		if cats[i], err = Open(st.DB()); err != nil {
			t.Fatal(err)
		}
	}
	src, err := cats[0].AddSource(Source{Kind: "scan", Label: "this machine"})
	if err != nil {
		t.Fatal(err)
	}
	const each = 100
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for i, c := range cats {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range each {
				name := fmt.Sprintf("w%d-%d", i, j)
				if _, err := c.PutVersion(NewVersion{Key: "skill:" + name, Kind: "skill", Name: name,
					Files: []File{{Path: "SKILL.md", Mode: 0o644, Content: []byte(name)}}, Origin: Origin{SourceID: src, Path: "/" + name}}); err != nil {
					errs <- fmt.Errorf("writer %d: %w", i, err)
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	var n int
	if err := cats[0].db.QueryRow(`SELECT COUNT(*) FROM catalog_versions`).Scan(&n); err != nil || n != 2*each {
		t.Fatalf("versions = %d, %v; want %d", n, err, 2*each)
	}
}
