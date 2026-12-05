package ingest

import (
	"bytes"
	"fmt"
	"path"
	"regexp"
	"strings"

	"appraisal/internal/catalog"
)

type section struct {
	Slug, Title string
	Body        []byte
}

var notSlug = regexp.MustCompile(`[^a-z0-9]+`)

func sections(body []byte) ([]byte, []section) {
	var preamble []byte
	var out []section
	seen := map[string]int{}
	fenced := false
	for _, line := range bytes.SplitAfter(body, []byte("\n")) {
		if bytes.HasPrefix(bytes.TrimSpace(line), []byte("```")) {
			fenced = !fenced
		}
		if !fenced && bytes.HasPrefix(line, []byte("# ")) {
			title := strings.TrimSpace(string(line[2:]))
			slug := strings.Trim(notSlug.ReplaceAllString(strings.ToLower(title), "-"), "-")
			if seen[slug]++; seen[slug] > 1 {
				slug = fmt.Sprintf("%s-%d", slug, seen[slug])
			}
			out = append(out, section{Slug: slug, Title: title})
		}
		if len(out) == 0 {
			preamble = append(preamble, line...)
		} else {
			out[len(out)-1].Body = append(out[len(out)-1].Body, line...)
		}
	}
	return preamble, out
}

type RuleKey struct {
	Key, Name, Slug string
	Index           int
	File            catalog.File
}

func Sections(body []byte) (preamble []byte, slugs []string, bodies [][]byte) {
	preamble, parts := sections(body)
	for _, p := range parts {
		slugs, bodies = append(slugs, p.Slug), append(bodies, p.Body)
	}
	return preamble, slugs, bodies
}

func RuleKeys(name string, body []byte, mode uint32) []RuleKey {
	if path.Base(name) == "RULES.md" && !strings.Contains(name, "/") {
		if _, parts := sections(body); len(parts) > 0 {
			out := make([]RuleKey, 0, len(parts))
			for i, p := range parts {
				n := name + "#" + p.Slug
				out = append(out, RuleKey{Key: catalog.ItemKey("rule", n, catalog.Scope{Global: true}), Name: n, Slug: p.Slug, Index: i,
					File: catalog.File{Path: p.Slug + ".md", Mode: mode, Content: p.Body}})
			}
			return out
		}
	}
	return []RuleKey{{Key: catalog.ItemKey("rule", name, catalog.Scope{Global: true}), Name: name,
		File: catalog.File{Path: path.Base(name), Mode: mode, Content: body}}}
}
