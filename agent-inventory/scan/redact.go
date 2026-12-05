package scan

import (
	"path/filepath"
	"regexp"
	"strings"
)

const masked = "<redacted>"

var tokenPatterns = []struct {
	name string
	re   *regexp.Regexp
}{
	{"private key", regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z ]*PRIVATE KEY-----`)},
	{"api key", regexp.MustCompile(`\b(?:sk-[A-Za-z0-9_-]{20,}|AKIA[0-9A-Z]{16}|AIza[0-9A-Za-z_-]{35})`)},
	{"github token", regexp.MustCompile(`\b(?:gh[opsur]_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{20,})`)},
	{"slack token", regexp.MustCompile(`\bxox[abprs]-[A-Za-z0-9-]{10,}`)},
	{"bearer token", regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/=-]{16,}`)},
	{"url credentials", regexp.MustCompile(`://[^/\s:@]+:[^/\s@]+@`)},
}

var secretKey = regexp.MustCompile(`(?i)("?[\w.-]*(?:api[_-]?key|token|secret|password|passwd|credential)[\w.-]*"?\s*[:=]\s*)("[^"]*"|'[^']*'|[^\s,#{\[][^\s,#}]*)`)

var plainValue = regexp.MustCompile(`^["']?(?:true|false|null|-?\d+(?:\.\d+)?)?["']?$`)

// redact masks credentials in content; key = value secrets only in config files, where they are values rather than prose.
func redact(path, content string) (string, []string) {
	var rules []string
	for _, p := range tokenPatterns {
		if !p.re.MatchString(content) {
			continue
		}
		rules = append(rules, p.name)
		replacement := masked
		if p.name == "url credentials" {
			replacement = "://" + masked + "@"
		}
		content = p.re.ReplaceAllLiteralString(content, replacement)
	}
	if configFile(path) {
		hit := false
		content = secretKey.ReplaceAllStringFunc(content, func(match string) string {
			m := secretKey.FindStringSubmatch(match)
			if plainValue.MatchString(m[2]) || strings.Contains(m[2], masked) {
				return match
			}
			hit = true
			return m[1] + `"` + masked + `"`
		})
		if hit {
			rules = append(rules, "secret setting")
		}
	}
	return content, rules
}

func configFile(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".json", ".toml", ".yaml", ".yml", ".env", ".ini", ".conf":
		return true
	}
	return strings.HasPrefix(filepath.Base(path), ".env")
}

// Redact masks secrets in a file's content and names what it masked.
func Redact(path, content string) (string, []string) { return redact(path, content) }
