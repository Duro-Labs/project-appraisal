package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/user"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"appraisal/internal/catalog"
	"github.com/Duro-Labs/project-appraisal/agent-inventory/scan"
)

// exportCatalog writes the skills and RULES.md sections active in Global as an inventory another catalog can import.
func exportCatalog(c *catalog.Catalog, file, host string, w io.Writer) error {
	global, err := c.GlobalWorkspace()
	if err != nil {
		return err
	}
	placements, err := c.Placements(catalog.PlacementFilter{WorkspaceID: global})
	if err != nil {
		return err
	}
	snap := scan.Snapshot{Schema: scan.Schema, GeneratedAt: time.Now().UTC(), Host: host, OS: runtime.GOOS,
		Homes: map[string]string{"claude": "~/.claude", "shared": "~/.agents"}, Workspaces: []string{}, Counts: map[string]int{}, Items: []scan.Entry{}}
	if u, err := user.Current(); err == nil {
		snap.User = u.Username
	}
	var sections []string
	skills, redacted := 0, 0
	for _, p := range placements {
		if p.State != "active" {
			continue
		}
		info, err := c.ItemInfo(p.ItemID)
		if err != nil {
			return err
		}
		files, err := c.VersionFiles(p.VersionID)
		if err != nil {
			return err
		}
		switch {
		case info.Kind == "skill" && info.Key == "skill:"+info.Name:
			entry := scan.Entry{Kind: "skill", Tool: "Claude", Name: info.Name, Scope: "Global", Global: true, Path: "~/.claude/skills/" + info.Name + "/SKILL.md"}
			for _, f := range files {
				ef := scan.EntryFile{Path: f.Path, Mode: f.Mode, Size: int64(len(f.Content)), Link: f.Link}
				if utf8.Valid(f.Content) {
					text, masked := scan.Redact(f.Path, string(f.Content))
					ef.Content, ef.Redacted = &text, masked
					redacted += len(masked)
				} else {
					b := base64.StdEncoding.EncodeToString(f.Content)
					ef.Base64 = &b
				}
				entry.Files = append(entry.Files, ef)
			}
			snap.Items = append(snap.Items, entry)
			skills++
		case info.Kind == "rule" && strings.HasPrefix(info.Key, "rule:RULES.md#") && len(files) == 1:
			text, masked := scan.Redact("RULES.md", string(files[0].Content))
			redacted += len(masked)
			sections = append(sections, strings.TrimRight(text, "\n")+"\n")
		}
	}
	if len(sections) > 0 {
		slices.Sort(sections)
		body := strings.Join(sections, "\n")
		snap.Items = append(snap.Items, scan.Entry{Kind: "rule", Tool: "Shared", Name: "RULES.md", Scope: "Global", Global: true, Path: "~/.agents/RULES.md", Content: &body, Size: int64(len(body))})
	}
	snap.Counts["skill"], snap.Counts["rule"] = skills, len(sections)
	out, err := json.MarshalIndent(snap, "", " ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(file, append(out, '\n'), 0o600); err != nil {
		return err
	}
	fmt.Fprintf(w, "wrote %s: %d skills, %d RULES.md sections, %d secrets masked\n", file, skills, len(sections), redacted)
	return nil
}
