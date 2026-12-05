package catalog

import (
	"path/filepath"
	"testing"

	"appraisal/internal/store"
)

func TestOpenMigratesFreshDatabase(t *testing.T) {
	c := open(t)
	var version, applied int
	if err := c.db.QueryRow(`SELECT MAX(version), COUNT(*) FROM catalog_migrations`).Scan(&version, &applied); err != nil {
		t.Fatal(err)
	}
	if last := migrations[len(migrations)-1].version; version != last || applied != len(migrations) {
		t.Fatalf("migrations: max %d of %d applied, want %d of %d", version, applied, last, len(migrations))
	}
	for _, table := range []string{"catalog_findings", "catalog_hook_bindings", "catalog_rule_blocks", "catalog_placements", "catalog_projections", "catalog_excludes", "catalog_takeovers", "catalog_backup_runs", "catalog_backups", "catalog_memory_lines", "catalog_exclusions", "catalog_setting_entries", "catalog_exclusion_excludes"} {
		var n int
		if err := c.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 1 {
			t.Fatalf("missing table %s", table)
		}
	}
}

func TestOpenUpgradesPhaseOneDatabaseWithDuplicateSources(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if _, err := st.DB().Exec(schemaV1); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(`INSERT INTO catalog_sources(id, kind, label, created_at) VALUES
		(1, 'scan', 'old', 1), (2, 'scan', 'old', 2)`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(`INSERT INTO catalog_items(id, key, kind, name) VALUES(1, 'rule:x', 'rule', 'x');
		INSERT INTO catalog_versions(id, item_id, digest, created_at) VALUES(1, 1, 'abc', 1);
		INSERT INTO catalog_origins(version_id, source_id, path) VALUES(1, 1, '/x'), (1, 2, '/x'), (1, 2, '/y')`); err != nil {
		t.Fatal(err)
	}
	c, err := Open(st.DB())
	if err != nil {
		t.Fatal(err)
	}
	var count int
	if err := c.db.QueryRow(`SELECT COUNT(*) FROM catalog_sources`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("sources = %d, %v", count, err)
	}
	if err := c.db.QueryRow(`SELECT COUNT(*) FROM catalog_origins WHERE source_id=1`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("origins = %d, %v", count, err)
	}
	if _, err := Open(st.DB()); err != nil {
		t.Fatalf("reopening upgraded database: %v", err)
	}
}

func TestAddSourceReusesIdentity(t *testing.T) {
	c := open(t)
	a, err := c.AddSource(Source{Kind: "scan", Label: "this machine", Host: "h"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := c.AddSource(Source{Kind: "scan", Label: "this machine", Host: "h"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := c.AddSource(Source{Kind: "branch", Label: "rules@all", Host: "h", Path: "/r"})
	if err != nil {
		t.Fatal(err)
	}
	if a != b || a == other {
		t.Fatalf("source IDs: %d, %d, %d", a, b, other)
	}
	if err := c.SetSourceCounts(a, map[string]int{"listed": 3}); err != nil {
		t.Fatal(err)
	}
	var counts string
	if err := c.db.QueryRow(`SELECT counts FROM catalog_sources WHERE id=?`, a).Scan(&counts); err != nil || counts != `{"listed":3}` {
		t.Fatalf("counts = %q, %v", counts, err)
	}
}
