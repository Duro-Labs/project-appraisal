package locations

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

var fixture = Table{Locations: []Location{
	{ID: "claude", Kind: "skill", Scope: "global", Dir: "{claude}/skills", Tools: []string{"Claude", "Cursor"}, Confirmed: true},
	{ID: "codex", Kind: "skill", Scope: "global", Dir: "{codex}/skills", Tools: []string{"Codex", "Cursor"}, Confirmed: true},
	{ID: "agents", Kind: "skill", Scope: "global", Dir: "{agents}/skills", Tools: []string{"Codex"}, Confirmed: true},
	{ID: "cursor", Kind: "skill", Scope: "global", Dir: "{cursor}/skills", Tools: []string{"Cursor"}, Confirmed: true},
	{ID: "p-claude", Kind: "skill", Scope: "project", Dir: "{ws}/.claude/skills", Tools: []string{"Claude", "Cursor"}, Confirmed: true},
	{ID: "p-agents", Kind: "skill", Scope: "project", Dir: "{ws}/.agents/skills", Tools: []string{"Codex"}, Confirmed: true},
	{ID: "p-cursor", Kind: "skill", Scope: "project", Dir: "{ws}/.cursor/skills", Tools: []string{"Cursor"}, Confirmed: true},
}}

func ids(c Choice) []string {
	var out []string
	for _, l := range c.Locations {
		out = append(out, l.ID)
	}
	return out
}

func TestChooseFewestLocationsWithoutLoadingTwice(t *testing.T) {
	for _, tc := range []struct {
		scope string
		tools []string
		want  []string
		extra []string
	}{
		{"global", []string{"Claude", "Cursor"}, []string{"claude"}, nil},
		{"global", []string{"Claude", "Codex", "Cursor"}, []string{"claude", "agents"}, nil},
		{"global", []string{"Codex", "Cursor"}, []string{"codex"}, nil},
		{"global", []string{"Codex"}, []string{"agents"}, nil},
		{"global", []string{"Cursor"}, []string{"cursor"}, nil},
		{"global", []string{"Claude"}, []string{"claude"}, []string{"Cursor"}},
		{"project", []string{"Claude", "Codex", "Cursor"}, []string{"p-claude", "p-agents"}, nil},
	} {
		got, err := fixture.Choose("skill", tc.scope, tc.tools)
		if err != nil {
			t.Fatalf("%s %v: %v", tc.scope, tc.tools, err)
		}
		if !slices.Equal(ids(got), tc.want) || !slices.Equal(got.Extra, tc.extra) || len(got.Twice) != 0 {
			t.Fatalf("%s %v: got %v extra %v twice %v; want %v extra %v", tc.scope, tc.tools, ids(got), got.Extra, got.Twice, tc.want, tc.extra)
		}
	}
	if _, err := fixture.Choose("skill", "global", []string{"Hermes"}); err == nil {
		t.Fatal("unknown tool accepted")
	}
	if _, err := fixture.Choose("rule", "global", []string{"Claude"}); err == nil {
		t.Fatal("kind without locations accepted")
	}
}

func TestResolveTemplates(t *testing.T) {
	h := Homes{Claude: "/h/.claude", Codex: "/h/.codex", Cursor: "/h/.cursor", Agents: "/h/.agents"}
	if got := fixture.Locations[0].Resolve(h, ""); got != filepath.FromSlash("/h/.claude/skills") {
		t.Fatalf("global: %s", got)
	}
	if got := fixture.Locations[4].Resolve(h, "/work/example-app"); got != filepath.FromSlash("/work/example-app/.claude/skills") {
		t.Fatalf("project: %s", got)
	}
}

func TestParseRejectsBadEntries(t *testing.T) {
	for _, body := range []string{
		`{"Locations":[{"ID":"a","Kind":"skill","Scope":"global","Dir":"{ws}/x","Tools":["Claude"]}]}`,
		`{"Locations":[{"ID":"a","Kind":"skill","Scope":"project","Dir":"{claude}/x","Tools":["Claude"]}]}`,
		`{"Locations":[{"ID":"a","Kind":"skill","Scope":"global","Dir":"{claude}/../x","Tools":["Claude"]}]}`,
		`{"Locations":[{"ID":"a","Kind":"skill","Scope":"global","Dir":"{claude}/x","Tools":["Hermes"]}]}`,
		`{"Locations":[{"ID":"a","Kind":"skill","Scope":"global","Dir":"{claude}/x","Tools":["Claude"]},{"ID":"a","Kind":"skill","Scope":"global","Dir":"{codex}/x","Tools":["Codex"]}]}`,
	} {
		if _, err := Parse([]byte(body)); err == nil {
			t.Fatalf("accepted %s", body)
		}
	}
}

func TestDefaultTableParsesAndCoversEveryToolInBothScopes(t *testing.T) {
	table, err := Default()
	if err != nil {
		t.Fatal(err)
	}
	for _, scope := range []string{"global", "project"} {
		if _, err := table.Choose("skill", scope, Tools); err != nil {
			t.Fatalf("%s: %v", scope, err)
		}
	}
	for _, l := range table.Locations {
		if strings.Contains(l.Dir, "/home/") || strings.Contains(l.Dir, "/data/") {
			t.Fatalf("resolved path in table: %s", l.Dir)
		}
	}
}
