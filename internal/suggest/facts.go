package suggest

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var depFacts = []struct {
	fact string
	re   *regexp.Regexp
}{
	{"laravel", regexp.MustCompile(`^laravel/framework$`)},
	{"livewire", regexp.MustCompile(`^livewire/livewire$`)},
	{"inertia", regexp.MustCompile(`^(inertiajs/inertia-laravel|@inertiajs/(react|vue3))$`)},
	{"pest", regexp.MustCompile(`^pestphp/pest$`)},
	{"docker", regexp.MustCompile(`^laravel/sail$`)},
	{"react", regexp.MustCompile(`^(react|react-dom)$`)},
	{"vue", regexp.MustCompile(`^vue$`)},
	{"next", regexp.MustCompile(`^next$`)},
	{"typescript", regexp.MustCompile(`^typescript$`)},
	{"playwright", regexp.MustCompile(`^@playwright/test$`)},
	{"sentry", regexp.MustCompile(`(?i)sentry`)},
	{"stripe", regexp.MustCompile(`(?i)(^|/)stripe`)},
	{"aws", regexp.MustCompile(`(?i)aws-sdk|^@aws-sdk/|aws-cdk`)},
}

var webFacts = []string{"react", "vue", "next", "laravel", "wordpress", "inertia", "livewire"}

func manifestKeys(path string, fields ...string) ([]string, bool) {
	body, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	var doc map[string]json.RawMessage
	if json.Unmarshal(body, &doc) != nil {
		return nil, true
	}
	var keys []string
	for _, field := range fields {
		var deps map[string]any
		if json.Unmarshal(doc[field], &deps) == nil {
			for k := range deps {
				keys = append(keys, k)
			}
		}
	}
	if field, ok := doc["type"]; ok {
		var t string
		if json.Unmarshal(field, &t) == nil && strings.HasPrefix(t, "wordpress-") {
			keys = append(keys, "\x00wordpress")
		}
	}
	return keys, true
}

func exists(dir string, patterns ...string) bool {
	for _, p := range patterns {
		if m, _ := filepath.Glob(filepath.Join(dir, p)); len(m) > 0 {
			return true
		}
	}
	return false
}

func fileMatches(re *regexp.Regexp, paths ...string) bool {
	for _, p := range paths {
		if body, err := os.ReadFile(p); err == nil && re.Match(body) {
			return true
		}
	}
	return false
}

var (
	pluginHeader = regexp.MustCompile(`(?m)^[\s/*#]*Plugin Name:`)
	themeHeader  = regexp.MustCompile(`(?m)^[\s/*]*Theme Name:`)
)

// Facts reads a folder's manifests into stack facts such as laravel, react, git and github.
func Facts(dir string) []string {
	var facts, deps []string
	add := func(f ...string) { facts = append(facts, f...) }
	if keys, ok := manifestKeys(filepath.Join(dir, "composer.json"), "require", "require-dev"); ok {
		add("php")
		deps = append(deps, keys...)
	}
	if keys, ok := manifestKeys(filepath.Join(dir, "package.json"), "dependencies", "devDependencies"); ok {
		add("js")
		deps = append(deps, keys...)
	}
	if slices.Contains(deps, "\x00wordpress") {
		add("wordpress")
	}
	for _, d := range depFacts {
		if slices.ContainsFunc(deps, d.re.MatchString) {
			add(d.fact)
		}
	}
	checks := []struct {
		fact string
		ok   bool
	}{
		{"playwright", exists(dir, "playwright.config.*")},
		{"shadcn", exists(dir, "components.json")},
		{"aws", exists(dir, "cdk.json", "serverless.yml")},
		{"rust", exists(dir, "Cargo.toml")},
		{"go", exists(dir, "go.mod")},
		{"python", exists(dir, "pyproject.toml", "requirements.txt", "setup.py")},
		{"ruby", exists(dir, "Gemfile")},
		{"docker", exists(dir, "Dockerfile", "docker-compose*.y*ml", "compose*.y*ml")},
		{"wordpress", exists(dir, "wp-config.php", "wp-load.php")},
		{"github", exists(dir, ".github")},
	}
	for _, c := range checks {
		if c.ok {
			add(c.fact)
		}
	}
	if php, _ := filepath.Glob(filepath.Join(dir, "*.php")); fileMatches(pluginHeader, php...) || fileMatches(themeHeader, filepath.Join(dir, "style.css")) {
		add("wordpress")
	}
	if exec.Command("git", "-C", dir, "rev-parse", "--git-dir").Run() == nil {
		add("git")
		if out, err := exec.Command("git", "-C", dir, "remote", "-v").Output(); err == nil && strings.Contains(string(out), "github.com") {
			add("github")
		}
	}
	return Normalize(facts)
}

// Normalize sorts and dedupes facts and adds web for web frameworks.
func Normalize(facts []string) []string {
	var out []string
	for _, f := range facts {
		if f = strings.TrimSpace(strings.ToLower(f)); f != "" {
			out = append(out, f)
		}
	}
	if slices.ContainsFunc(out, func(f string) bool { return slices.Contains(webFacts, f) }) {
		out = append(out, "web")
	}
	slices.Sort(out)
	return slices.Compact(out)
}
