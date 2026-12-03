package ingest

import (
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

var headingLine = regexp.MustCompile(`^#{1,6}\s+(.+?)\s*#*\s*$`)

func describe(body []byte) string {
	text := strings.ReplaceAll(string(body), "\r\n", "\n")
	if rest, ok := strings.CutPrefix(text, "---\n"); ok {
		if front, _, ok := strings.Cut(rest, "\n---"); ok {
			var meta struct {
				Description string `yaml:"description"`
			}
			if yaml.Unmarshal([]byte(front), &meta) == nil && strings.TrimSpace(meta.Description) != "" {
				return clip(meta.Description)
			}
		}
	}
	fenced := false
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			fenced = !fenced
			continue
		}
		if m := headingLine.FindStringSubmatch(line); !fenced && m != nil {
			return clip(m[1])
		}
	}
	return ""
}

func clip(s string) string {
	runes := []rune(strings.Join(strings.Fields(s), " "))
	return string(runes[:min(len(runes), 300)])
}
