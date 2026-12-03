package ingest

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"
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
