// Command agent-inventory maps every Claude Code, Codex, Cursor and Hermes skill, rule, memory and hook on this machine into one JSON file.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Duro-Labs/project-appraisal/agent-inventory/scan"
)

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(v string) error { *m = append(*m, v); return nil }

func main() {
	home, err := os.UserHomeDir()
	if err != nil {
		fatal(err)
	}
	host, _ := os.Hostname()
	var scanRoots, workspaces multi
	out := flag.String("o", fmt.Sprintf("agent-inventory-%s-%s.json", host, time.Now().Format("2006-01-02")), "output file, - for stdout")
	noContent := flag.Bool("no-content", false, "leave file contents out (names, paths and hashes only)")
	copies := flag.Bool("copies", false, "keep identical copies of a file in other worktrees as separate items")
	noSessions := flag.Bool("no-sessions", false, "skip finding project folders from session history")
	depth := flag.Int("depth", 4, "how deep --scan looks for git repos")
	flag.Var(&scanRoots, "scan", "also inventory every git repo under this folder (repeatable)")
	flag.Var(&workspaces, "workspace", "also inventory this project folder (repeatable)")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "usage: agent-inventory [flags]\n\nWrites every skill, rule, memory and hook that Claude Code, Codex, Cursor and Hermes load on this machine to one JSON file.\nSecrets in file contents are redacted; review the file before sharing it.\n\n")
		flag.PrintDefaults()
	}
	flag.Parse()

	dataHome := envOr("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	cfg := scan.Config{
		ClaudeHome: envOr("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude")),
		CodexHome:  envOr("CODEX_HOME", filepath.Join(home, ".codex")),
		CursorHome: filepath.Join(home, ".cursor"),
		HermesHome: envOr("HERMES_HOME", defaultHermesHome(home, dataHome)),
		SharedHome: filepath.Join(home, ".agents"),
		KeepCopies: *copies,
	}
	if !*noSessions {
		cfg.Workspaces = scan.SessionWorkspaces(scan.SessionHomes{ClaudeProjects: filepath.Join(cfg.ClaudeHome, "projects"), CodexHome: cfg.CodexHome, HermesHome: cfg.HermesHome, CursorHome: cfg.CursorHome, CursorUserDirs: scan.CursorUserDirs(home)})
	}
	for _, root := range scanRoots {
		cfg.Workspaces = append(cfg.Workspaces, scan.ScanRepos(absolute(root), *depth)...)
	}
	for _, dir := range workspaces {
		cfg.Workspaces = append(cfg.Workspaces, absolute(dir))
	}
	slices.Sort(cfg.Workspaces)
	cfg.Workspaces = slices.Compact(cfg.Workspaces)

	snap, err := scan.Build(scan.Options{Home: home, Config: cfg, Content: !*noContent})
	if err != nil {
		fatal(err)
	}
	var w io.Writer = os.Stdout
	if *out != "-" {
		f, err := os.OpenFile(*out, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			fatal(err)
		}
		defer f.Close()
		w = f
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(snap); err != nil {
		fatal(err)
	}
	redacted := 0
	for _, e := range snap.Items {
		if len(e.Redacted) > 0 {
			redacted++
		}
	}
	fmt.Fprintf(os.Stderr, "%d workspaces · skills %d · rules %d · memory %d · hooks %d · %d files with redacted secrets\n",
		len(snap.Workspaces), snap.Counts["skill"], snap.Counts["rule"], snap.Counts["memory"], snap.Counts["hook"], redacted)
	if *out != "-" {
		fmt.Fprintln(os.Stderr, "wrote", *out)
	}
}

func defaultHermesHome(home, dataHome string) string {
	if dir := filepath.Join(dataHome, "hermes"); dirExists(dir) {
		return dir
	}
	return filepath.Join(home, ".hermes")
}

func absolute(dir string) string {
	if abs, err := filepath.Abs(dir); err == nil {
		return abs
	}
	return dir
}

func dirExists(dir string) bool { info, err := os.Stat(dir); return err == nil && info.IsDir() }

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "agent-inventory:", err)
	os.Exit(1)
}
