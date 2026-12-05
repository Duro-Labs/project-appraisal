package suggest

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
)

// Item is a catalog item a project could take, with the ID the tags file knows it by.
type Item struct {
	Kind, Key, ID, Description string
	Placed                     bool
}

type Tag struct{ Tags, Source string }

// Tags maps "kind\tid" to its tags, as kept in a tags file: kind<TAB>id<TAB>tags<TAB>source.
type Tags map[string]Tag

var tagPattern = regexp.MustCompile(`^(core|extra|personal|skip|stack:[a-z0-9.+-]+|needs:(git|github|docker))$`)

func ReadTags(path string) (Tags, error) {
	tags := Tags{}
	body, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return tags, nil
	}
	if err != nil {
		return nil, err
	}
	sc := bufio.NewScanner(bytes.NewReader(body))
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) >= 3 {
			src := ""
			if len(f) > 3 {
				src = f[3]
			}
			tags[f[0]+"\t"+f[1]] = Tag{Tags: f[2], Source: src}
		}
	}
	return tags, sc.Err()
}

// ValidTags reports whether a space-separated tag list uses only the known vocabulary.
func ValidTags(s string) bool {
	words := strings.Fields(s)
	return len(words) > 0 && !slices.ContainsFunc(words, func(w string) bool { return !tagPattern.MatchString(w) })
}

func AppendTags(path string, lines []string) error {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if info, _ := f.Stat(); info.Size() == 0 {
		fmt.Fprint(f, "# kind\tid\ttags\tsource\n")
	}
	for _, l := range lines {
		fmt.Fprintln(f, l)
	}
	return f.Close()
}

type Pick struct {
	Item
	Group   string
	Extra   bool
	Matched []string
}

// Match returns the items whose tags fit the facts: core items, and stack:<x> items whose x is a fact,
// minus personal and skip items and items whose needs:<x> is missing.
func Match(items []Item, tags Tags, facts []string) []Pick {
	var picks []Pick
	for _, it := range items {
		t, ok := tags[it.Kind+"\t"+it.ID]
		if !ok {
			continue
		}
		p := Pick{Item: it}
		fits, blocked := false, false
		for _, w := range strings.Fields(t.Tags) {
			switch {
			case w == "personal" || w == "skip":
				blocked = true
			case w == "extra":
				p.Extra = true
			case w == "core":
				fits = true
				if p.Group == "" {
					p.Group = "core"
				}
			case strings.HasPrefix(w, "stack:"):
				if s := strings.TrimPrefix(w, "stack:"); slices.Contains(facts, s) {
					fits = true
					p.Matched = append(p.Matched, s)
					if p.Group == "" || p.Group == "core" {
						p.Group = s
					}
				}
			case strings.HasPrefix(w, "needs:"):
				if !slices.Contains(facts, strings.TrimPrefix(w, "needs:")) {
					blocked = true
				}
			}
		}
		if fits && !blocked {
			picks = append(picks, p)
		}
	}
	slices.SortFunc(picks, func(a, b Pick) int {
		return strings.Compare(groupOrder(a)+"\t"+a.Kind+"\t"+a.ID, groupOrder(b)+"\t"+b.Kind+"\t"+b.ID)
	})
	return picks
}

func groupOrder(p Pick) string {
	g := p.Group
	if g == "core" {
		g = "\x00"
	}
	if p.Extra {
		g = "~" + g
	}
	return g
}

// Untagged lists the items the tags file has no line for.
func Untagged(items []Item, tags Tags) []Item {
	var out []Item
	for _, it := range items {
		if _, ok := tags[it.Kind+"\t"+it.ID]; !ok {
			out = append(out, it)
		}
	}
	return out
}

const tagPrompt = `Tag each item for a tool that suggests agent skills and rules for software projects.
Allowed tags (space-separated, one or more):
  core          useful in any software project
  extra         add to core or stack:<x> when useful but not essential (listed, not imported by default)
  stack:<x>     only for projects using x (lowercase: php, laravel, js, react, vue, rust, go, python, wordpress, docker, aws, web, ...)
  needs:git | needs:github | needs:docker   also requires that
  personal      the owner's own workflow or machine, not tied to a project
  skip          tied to one product/company, outdated, or a duplicate
Answer ONLY with one line per item: kind<TAB>id<TAB>tags. No other text.
Items (kind<TAB>id<TAB>description):
`

// TagPrompt is what the model is asked to tag untagged items.
func TagPrompt(items []Item) string {
	var b strings.Builder
	b.WriteString(tagPrompt)
	for _, it := range items {
		desc := it.Description
		if len(desc) > 150 {
			desc = desc[:150]
		}
		fmt.Fprintf(&b, "%s\t%s\t%s\n", it.Kind, it.ID, strings.ReplaceAll(desc, "\t", " "))
	}
	return b.String()
}

// ParseTagAnswer keeps the answer lines that tag an asked item with valid tags, as tags-file lines with source auto.
func ParseTagAnswer(answer string, asked []Item) []string {
	want := map[string]bool{}
	for _, it := range asked {
		want[it.Kind+"\t"+it.ID] = true
	}
	var out []string
	for _, line := range strings.Split(answer, "\n") {
		f := strings.Split(strings.TrimSpace(line), "\t")
		if len(f) >= 3 && want[f[0]+"\t"+f[1]] && ValidTags(f[2]) {
			out = append(out, f[0]+"\t"+f[1]+"\t"+f[2]+"\tauto")
			delete(want, f[0]+"\t"+f[1])
		}
	}
	return out
}

const scopeVocab = "php laravel symfony js react vue next typescript inertia livewire pest phpunit mysql mariadb sqlite postgres redis docker rust go python ruby wordpress aws stripe sentry playwright shadcn tailwind git github web"

// ScopePrompt asks which technologies a written brief implies.
func ScopePrompt(brief string) string {
	return fmt.Sprintf("From this project brief, list the technologies the project will use. Use ONLY words from this list, one per line, nothing else: %s\nInclude a word only if the brief clearly implies it. When the brief offers alternatives (e.g. \"Laravel or Symfony\", \"MySQL, MariaDB, SQLite\"), include each alternative. Include web for any web application, and git for any code project.\n\nBrief:\n%s\n", scopeVocab, brief)
}

// ParseScopeAnswer keeps the vocabulary words of a scope answer.
func ParseScopeAnswer(answer string) []string {
	vocab := strings.Fields(scopeVocab)
	var out []string
	for _, line := range strings.Split(answer, "\n") {
		if w := strings.TrimSpace(line); slices.Contains(vocab, w) {
			out = append(out, w)
		}
	}
	return Normalize(out)
}

// LegacyID is the ID the tags file uses for a catalog item: the skill name, rules/<section> or runtime/<tool>.
func LegacyID(kind, key, name string) string {
	switch kind {
	case "skill":
		return name
	case "rule":
		if section, ok := strings.CutPrefix(key, "rule:RULES.md#"); ok {
			return "rules/" + section
		}
		if note, ok := strings.CutPrefix(key, "rule:runtime/"); ok {
			return "runtime/" + strings.TrimSuffix(note, ".md")
		}
	}
	return ""
}
