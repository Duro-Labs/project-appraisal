package suggest

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func write(t *testing.T, path, body string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestFactsFromManifests(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "composer.json"), `{"require":{"laravel/framework":"^12"},"require-dev":{"pestphp/pest":"^3"}}`)
	write(t, filepath.Join(dir, "package.json"), `{"devDependencies":{"react":"19","typescript":"5"}}`)
	write(t, filepath.Join(dir, "Dockerfile"), "FROM scratch\n")
	if out, err := exec.Command("git", "-C", dir, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("%s", out)
	}
	exec.Command("git", "-C", dir, "remote", "add", "origin", "https://github.com/example-org/example-app.git").Run()
	want := []string{"docker", "git", "github", "js", "laravel", "pest", "php", "react", "typescript", "web"}
	if got := Facts(dir); !slices.Equal(got, want) {
		t.Fatalf("facts %v, want %v", got, want)
	}
	if got := Facts(t.TempDir()); len(got) != 0 {
		t.Fatalf("empty folder facts %v", got)
	}
}

func TestMatchHonoursStackNeedsAndBlocks(t *testing.T) {
	tags := Tags{
		"skill\tcreate-pr":  {Tags: "core needs:github"},
		"skill\tlaravel-x":  {Tags: "stack:laravel"},
		"skill\tvue-x":      {Tags: "stack:vue"},
		"skill\tmine":       {Tags: "core personal"},
		"skill\tnice":       {Tags: "core extra"},
		"rule\trules/style": {Tags: "core"},
	}
	items := []Item{{Kind: "skill", ID: "create-pr"}, {Kind: "skill", ID: "laravel-x"}, {Kind: "skill", ID: "vue-x"}, {Kind: "skill", ID: "mine"}, {Kind: "skill", ID: "nice"}, {Kind: "rule", ID: "rules/style"}, {Kind: "skill", ID: "untagged"}}
	var got []string
	for _, p := range Match(items, tags, []string{"git", "laravel", "php"}) {
		got = append(got, p.Group+":"+p.ID+map[bool]string{true: "+extra"}[p.Extra])
	}
	want := []string{"core:rules/style", "laravel:laravel-x", "core:nice+extra"}
	if !slices.Equal(got, want) {
		t.Fatalf("picks %v, want %v", got, want)
	}
	if u := Untagged(items, tags); len(u) != 1 || u[0].ID != "untagged" {
		t.Fatalf("untagged %v", u)
	}
}

func TestTagAnswerKeepsOnlyAskedValidLines(t *testing.T) {
	asked := []Item{{Kind: "skill", ID: "a"}, {Kind: "skill", ID: "b"}}
	answer := "skill\ta\tcore stack:go\nskill\tb\tamazing\nskill\tz\tcore\nnoise\n"
	if got := ParseTagAnswer(answer, asked); !slices.Equal(got, []string{"skill\ta\tcore stack:go\tauto"}) {
		t.Fatalf("%q", got)
	}
	if !strings.Contains(TagPrompt(asked), "skill\ta\t") {
		t.Fatal("prompt lacks the item")
	}
	if got := ParseScopeAnswer("laravel\nMagic\nmysql\n"); !slices.Equal(got, []string{"laravel", "mysql", "web"}) {
		t.Fatalf("scope %v", got)
	}
}

func TestTagsFileRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tags.tsv")
	if err := AppendTags(path, []string{"skill\ta\tcore\tauto"}); err != nil {
		t.Fatal(err)
	}
	tags, err := ReadTags(path)
	if err != nil || tags["skill\ta"].Tags != "core" || len(tags) != 1 {
		t.Fatalf("%v %v", tags, err)
	}
}

func TestLegacyID(t *testing.T) {
	for _, c := range [][4]string{
		{"skill", "skill:create-pr", "create-pr", "create-pr"},
		{"rule", "rule:RULES.md#output-discipline", "RULES.md#output-discipline", "rules/output-discipline"},
		{"rule", "rule:runtime/claude.md", "runtime/claude.md", "runtime/claude"},
		{"memory", "memory:x", "x", ""},
	} {
		if got := LegacyID(c[0], c[1], c[2]); got != c[3] {
			t.Fatalf("%v: %q", c, got)
		}
	}
}
