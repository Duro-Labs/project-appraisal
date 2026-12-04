package scan

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const Schema = "agent-inventory/2"

type Options struct {
	Home    string
	Config  Config
	Content bool
}

type Snapshot struct {
	Schema      string            `json:"schema"`
	GeneratedAt time.Time         `json:"generated_at"`
	Host        string            `json:"host"`
	User        string            `json:"user"`
	OS          string            `json:"os"`
	Homes       map[string]string `json:"homes"`
	Workspaces  []string          `json:"workspaces"`
	Counts      map[string]int    `json:"counts"`
	Items       []Entry           `json:"items"`
}

type Entry struct {
	Kind     string            `json:"kind"`
	Tool     string            `json:"tool"`
	Also     []string          `json:"also,omitempty"`
	Name     string            `json:"name"`
	Scope    string            `json:"scope"`
	Global   bool              `json:"global"`
	Path     string            `json:"path"`
	Repo     *Repo             `json:"repo,omitempty"`
	Plugin   string            `json:"plugin,omitempty"`
	Builtin  string            `json:"builtin,omitempty"`
	Off      string            `json:"off,omitempty"`
	OffFor   map[string]string `json:"off_for,omitempty"`
	RunBy    []string          `json:"run_by,omitempty"`
	Copies   []string          `json:"copies,omitempty"`
	Size     int64             `json:"size"`
	Modified time.Time         `json:"modified"`
	SHA256   string            `json:"sha256,omitempty"`
	Content  *string           `json:"content,omitempty"`
	Redacted []string          `json:"redacted,omitempty"`
	Error    string            `json:"error,omitempty"`
	Files    []EntryFile       `json:"files,omitempty"`
}

type EntryFile struct {
	Path     string   `json:"path"`
	Size     int64    `json:"size"`
	Mode     uint32   `json:"mode"`
	Link     string   `json:"link,omitempty"`
	SHA256   string   `json:"sha256,omitempty"`
	Content  *string  `json:"content,omitempty"`
	Base64   *string  `json:"base64,omitempty"`
	Redacted []string `json:"redacted,omitempty"`
	Error    string   `json:"error,omitempty"`
}

// Repo identifies a project file across machines: the origin remote without credentials, and the path inside the repo.
type Repo struct {
	Remote string `json:"remote,omitempty"`
	Path   string `json:"path"`
}

func Build(opts Options) (Snapshot, error) {
	items, err := List(opts.Config)
	if err != nil {
		return Snapshot{}, err
	}
	host, _ := os.Hostname()
	snap := Snapshot{Schema: Schema, GeneratedAt: time.Now().UTC(), Host: host, OS: runtime.GOOS + "/" + runtime.GOARCH,
		Homes: map[string]string{}, Workspaces: []string{}, Counts: map[string]int{}, Items: []Entry{}}
	if u, err := user.Current(); err == nil {
		snap.User = u.Username
	}
	for tool, dir := range map[string]string{"claude": opts.Config.ClaudeHome, "codex": opts.Config.CodexHome, "cursor": opts.Config.CursorHome, "hermes": opts.Config.HermesHome, "shared": opts.Config.SharedHome} {
		if dir != "" {
			snap.Homes[tool] = tilde(opts.Home, dir)
		}
	}
	for _, dir := range opts.Config.Workspaces {
		snap.Workspaces = append(snap.Workspaces, tilde(opts.Home, dir))
	}
	slices.Sort(snap.Workspaces)
	snap.Workspaces = slices.Compact(snap.Workspaces)
	remotes := map[string]string{}
	for _, item := range items {
		e := Entry{Kind: item.Kind, Tool: item.Provider, Also: item.Also, Name: item.Name, Scope: item.Scope, Global: item.Global,
			Path: tilde(opts.Home, item.Path), Plugin: item.Plugin, Builtin: item.Builtin, Off: item.Off, OffFor: item.OffFor,
			RunBy: item.RunBy, Size: item.Size, Modified: item.Modified.UTC(), SHA256: item.Hash, Error: item.Error}
		if filepath.IsAbs(e.Scope) {
			e.Scope = tilde(opts.Home, e.Scope)
		}
		for _, copy := range item.Copies {
			e.Copies = append(e.Copies, tilde(opts.Home, copy))
		}
		if root, common, ok := Checkout(item.Path); ok {
			if _, seen := remotes[common]; !seen {
				remotes[common] = OriginRemote(common)
			}
			if rel, err := filepath.Rel(root, item.Path); err == nil {
				e.Repo = &Repo{Remote: remotes[common], Path: filepath.ToSlash(rel)}
			}
		}
		if opts.Content && item.Error == "" {
			if body, err := os.ReadFile(item.Path); err == nil {
				text, rules := redact(item.Path, string(body))
				e.Content, e.Redacted = &text, rules
			}
		}
		if item.Kind == "skill" {
			e.Files = bundleEntries(item.Path, opts.Content)
		}
		snap.Items = append(snap.Items, e)
		snap.Counts[e.Kind]++
	}
	return snap, nil
}

func tilde(home, path string) string {
	if home != "" {
		if rel, err := filepath.Rel(home, path); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			if rel == "." {
				return "~"
			}
			return "~/" + filepath.ToSlash(rel)
		}
	}
	return filepath.ToSlash(path)
}

var remoteURL = regexp.MustCompile(`(?m)^\s*url\s*=\s*(\S+)`)

func OriginRemote(gitCommon string) string {
	body, err := os.ReadFile(filepath.Join(gitCommon, "config"))
	if err != nil {
		return ""
	}
	text := string(body)
	i := strings.Index(text, `[remote "origin"]`)
	if i < 0 {
		i = strings.Index(text, `[remote "`)
	}
	if i < 0 {
		return ""
	}
	if m := remoteURL.FindStringSubmatch(text[i:]); m != nil {
		return normalizeRemote(m[1])
	}
	return ""
}

var scpRemote = regexp.MustCompile(`^(?:[^@/]+@)?([^:/]+):(.+)$`)

// normalizeRemote reduces every URL form of a remote to host/path, lower-cased, without credentials, port or .git.
func normalizeRemote(raw string) string {
	s := raw
	if i := strings.Index(s, "://"); i >= 0 {
		host, rest, _ := strings.Cut(s[i+3:], "/")
		if at := strings.LastIndex(host, "@"); at >= 0 {
			host = host[at+1:]
		}
		host, _, _ = strings.Cut(host, ":")
		s = host + "/" + rest
	} else if m := scpRemote.FindStringSubmatch(s); m != nil {
		s = m[1] + "/" + m[2]
	}
	return strings.ToLower(strings.TrimSuffix(strings.TrimSuffix(s, "/"), ".git"))
}

func bundleEntries(skillMD string, content bool) []EntryFile {
	files, err := SkillFiles(skillMD)
	if err != nil {
		return []EntryFile{{Path: ".", Error: err.Error()}}
	}
	out := make([]EntryFile, 0, len(files))
	for _, f := range files {
		e := EntryFile{Path: f.Path, Size: f.Size, Mode: f.Mode, Link: f.Link, Error: f.Error}
		if f.Abs == "" {
			out = append(out, e)
			continue
		}
		if f.Size > MaxContent {
			e.Error = ErrTooLarge.Error()
			if e.SHA256, err = HashFile(f.Abs); err != nil {
				e.Error = err.Error()
			}
			out = append(out, e)
			continue
		}
		body, err := os.ReadFile(f.Abs)
		if err != nil {
			e.Error = err.Error()
			out = append(out, e)
			continue
		}
		e.SHA256 = Hash(body)
		if content {
			if utf8.Valid(body) && !bytes.ContainsRune(body, 0) {
				text, rules := redact(f.Abs, string(body))
				e.Content, e.Redacted = &text, rules
			} else {
				encoded := base64.StdEncoding.EncodeToString(body)
				e.Base64 = &encoded
			}
		}
		out = append(out, e)
	}
	return out
}

func HashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
