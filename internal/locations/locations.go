package locations

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

var Tools = []string{"Claude", "Codex", "Cursor", "Hermes"}

const maxCandidates = 12

var (
	kinds       = []string{"skill", "rule", "memory", "hook"}
	scopes      = []string{"global", "project"}
	globalRoots = []string{"{claude}", "{codex}", "{cursor}", "{agents}"}
)

type Location struct {
	ID, Kind, Scope, Dir string
	Tools                []string
	Confirmed            bool
}

type Table struct {
	Note, Tested string
	Locations    []Location
}

type Homes struct{ Claude, Codex, Cursor, Agents string }

type Choice struct {
	Locations []Location
	Extra     []string
	Twice     []string
}

//go:embed locations.json
var defaultTable []byte

func Default() (Table, error) { return Parse(defaultTable) }

func Load(path string) (Table, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Table{}, err
	}
	return Parse(b)
}

func Parse(b []byte) (Table, error) {
	var t Table
	if err := json.Unmarshal(b, &t); err != nil {
		return Table{}, fmt.Errorf("locations: %w", err)
	}
	seen := map[string]bool{}
	for _, l := range t.Locations {
		if err := validate(l, seen); err != nil {
			return Table{}, fmt.Errorf("locations: entry %q: %w", l.ID, err)
		}
		seen[l.ID] = true
	}
	return t, nil
}

func validate(l Location, seen map[string]bool) error {
	switch {
	case l.ID == "":
		return fmt.Errorf("empty ID")
	case seen[l.ID]:
		return fmt.Errorf("duplicate ID")
	case !slices.Contains(kinds, l.Kind):
		return fmt.Errorf("kind %q is not one of %s", l.Kind, strings.Join(kinds, ", "))
	case !slices.Contains(scopes, l.Scope):
		return fmt.Errorf("scope %q is not global or project", l.Scope)
	case strings.Contains(l.Dir, ".."):
		return fmt.Errorf("Dir %q contains ..", l.Dir)
	case len(l.Tools) == 0:
		return fmt.Errorf("no Tools")
	}
	if l.Scope == "project" {
		if !strings.HasPrefix(l.Dir, "{ws}/") {
			return fmt.Errorf("project Dir %q must start with {ws}/", l.Dir)
		}
	} else if !slices.ContainsFunc(globalRoots, func(r string) bool { return strings.HasPrefix(l.Dir, r+"/") }) {
		return fmt.Errorf("global Dir %q must start with one of %s", l.Dir, strings.Join(globalRoots, ", "))
	}
	for _, tool := range l.Tools {
		if !slices.Contains(Tools, tool) {
			return fmt.Errorf("unknown tool %q", tool)
		}
	}
	return nil
}

func (t Table) For(kind, scope string) []Location {
	var out []Location
	for _, l := range t.Locations {
		if l.Kind == kind && l.Scope == scope {
			out = append(out, l)
		}
	}
	return out
}

func (t Table) Choose(kind, scope string, tools []string) (Choice, error) {
	for _, tool := range tools {
		if !slices.Contains(Tools, tool) {
			return Choice{}, fmt.Errorf("unknown tool %q", tool)
		}
	}
	candidates := t.For(kind, scope)
	if len(candidates) > maxCandidates {
		return Choice{}, fmt.Errorf("%d %s %s locations: too many to choose from", len(candidates), scope, kind)
	}
	var best Choice
	var bestScore []int
	for mask := 1; mask < 1<<len(candidates); mask++ {
		var chosen []Location
		reach := map[string]int{}
		order := 0
		for i, loc := range candidates {
			if mask&(1<<i) == 0 {
				continue
			}
			chosen, order = append(chosen, loc), order+i
			for _, tool := range loc.Tools {
				reach[tool]++
			}
		}
		if slices.ContainsFunc(tools, func(tool string) bool { return reach[tool] == 0 }) {
			continue
		}
		var extra, twice []string
		for _, tool := range Tools {
			if reach[tool] > 1 {
				twice = append(twice, tool)
			}
			if reach[tool] > 0 && !slices.Contains(tools, tool) {
				extra = append(extra, tool)
			}
		}
		score := []int{len(twice), len(chosen), len(extra), order}
		if bestScore == nil || slices.Compare(score, bestScore) < 0 {
			best, bestScore = Choice{Locations: chosen, Extra: extra, Twice: twice}, score
		}
	}
	if bestScore == nil {
		return Choice{}, fmt.Errorf("no %s %s location reaches %s", scope, kind, strings.Join(tools, ", "))
	}
	return best, nil
}

func (l Location) Resolve(h Homes, workspace string) string {
	roots := map[string]string{"{claude}": h.Claude, "{codex}": h.Codex, "{cursor}": h.Cursor, "{agents}": h.Agents, "{ws}": workspace}
	for tmpl, root := range roots {
		if rest, ok := strings.CutPrefix(l.Dir, tmpl+"/"); ok {
			return filepath.Join(root, filepath.FromSlash(rest))
		}
	}
	return filepath.FromSlash(l.Dir)
}
