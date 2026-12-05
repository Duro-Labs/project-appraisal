package environment

import (
	"os"
	"path/filepath"

	"appraisal/internal/catalog"
	"appraisal/internal/ingest"
)

const fixtureRules = "<!-- fixture preamble -->\n\n# House rules\nUse tabs.\n\n# Commit style\nShort subjects.\n"

func (f *fixture) ruleFile(rel, body string) string {
	f.t.Helper()
	path := filepath.Join(f.home, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		f.t.Fatal(err)
	}
	return path
}

func (f *fixture) ingestRules(name, path string, tools ...string) map[string]catalog.Ref {
	f.t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		f.t.Fatal(err)
	}
	out := map[string]catalog.Ref{}
	for _, k := range ingest.RuleKeys(name, body, 0o644) {
		ref, err := f.c.PutVersion(catalog.NewVersion{Key: k.Key, Kind: "rule", Name: k.Name, Tools: tools, Files: []catalog.File{k.File},
			Origin: catalog.Origin{SourceID: f.src, Path: path}})
		if err != nil {
			f.t.Fatal(err)
		}
		out[k.Key] = ref
	}
	return out
}
