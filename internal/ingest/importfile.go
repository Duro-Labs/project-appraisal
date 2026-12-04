package ingest

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"appraisal/internal/catalog"
	"github.com/Duro-Labs/project-appraisal/agent-inventory/scan"
)

func Import(c *catalog.Catalog, file string) (Report, error) {
	body, err := os.ReadFile(file)
	if err != nil {
		return Report{}, err
	}
	var snapshot scan.Snapshot
	if err := json.Unmarshal(body, &snapshot); err != nil {
		return Report{}, err
	}
	if snapshot.Schema != "agent-inventory/1" && snapshot.Schema != scan.Schema {
		return Report{}, fmt.Errorf("unsupported inventory schema %q", snapshot.Schema)
	}
	abs, err := filepath.Abs(file)
	if err != nil {
		return Report{}, err
	}
	src, err := c.AddSource(catalog.Source{Kind: "import", Label: snapshot.User + "@" + snapshot.Host, Host: snapshot.Host, User: snapshot.User, Path: abs})
	if err != nil {
		return Report{}, err
	}
	report := newReport()
	report.SourceIDs = []int64{src}
	report.Listed = len(snapshot.Items)
	rootRemote := map[string]string{}
	for _, entry := range snapshot.Items {
		if entry.Repo != nil && entry.Repo.Remote != "" && entry.Path == entry.Scope+"/"+entry.Repo.Path {
			rootRemote[entry.Scope] = entry.Repo.Remote
		}
	}
	var findings []catalog.Finding
	plugins := map[string][]scan.Entry{}
	for _, entry := range snapshot.Items {
		finding := catalog.Finding{Path: entry.Path, Kind: entry.Kind, Tool: entry.Tool, Name: entry.Name, Builtin: entry.Builtin}
		if entry.Builtin != "" {
			findings = append(findings, finding)
			report.Builtin++
			continue
		}
		if entry.Plugin != "" && entry.Kind == "skill" {
			plugins[entry.Plugin] = append(plugins[entry.Plugin], entry)
			continue
		}
		if err := importEntry(c, src, snapshot, rootRemote, entry, finding, &report, &findings); err != nil {
			return report, err
		}
	}
	for key, entries := range plugins {
		var files []catalog.File
		var notes []string
		var description string
		for _, entry := range entries {
			bundle, bundleNotes := inventoryFiles(snapshot.Schema, entry)
			_, skillName, ok := strings.Cut(entry.Name, ":")
			if !ok {
				skillName = entry.Name
			}
			for _, file := range bundle {
				file.Path = path.Join("skills", skillName, file.Path)
				files = append(files, file)
				if description == "" && strings.HasSuffix(file.Path, "/SKILL.md") {
					description = describe(file.Content)
				}
			}
			notes = append(notes, bundleNotes...)
		}
		if len(files) == 0 {
			for _, entry := range entries {
				appendRejected(&findings, &report, catalog.Finding{Path: entry.Path, Kind: entry.Kind, Tool: entry.Tool, Name: entry.Name}, "no content in the inventory")
			}
			continue
		}
		itemKey, err := itemKey("plugin", key, place{Global: true})
		if err != nil {
			return report, err
		}
		ref, err := c.PutVersion(catalog.NewVersion{Key: itemKey, Kind: "plugin", Name: key, Description: description, Tools: []string{"Claude"}, Files: files, Notes: notes,
			Origin: catalog.Origin{SourceID: src, Path: entries[0].Path, Workspace: "global"}})
		if err != nil {
			for _, entry := range entries {
				appendRejected(&findings, &report, catalog.Finding{Path: entry.Path, Kind: entry.Kind, Tool: entry.Tool, Name: entry.Name}, "rejected: "+err.Error())
			}
			continue
		}
		report.add(ref)
		for _, entry := range entries {
			findings = append(findings, catalog.Finding{Path: entry.Path, Kind: entry.Kind, Tool: entry.Tool, Name: entry.Name, ItemID: ref.ItemID, VersionID: ref.VersionID, Digest: catalog.Digest(files)})
		}
	}
	if err := c.ReplaceFindings(src, findings); err != nil {
		return report, err
	}
	return report, c.SetSourceCounts(src, report.Counts())
}

func importEntry(c *catalog.Catalog, src int64, snapshot scan.Snapshot, rootRemote map[string]string, entry scan.Entry, finding catalog.Finding, report *Report, findings *[]catalog.Finding) error {
	var body []byte
	if entry.Content != nil {
		body = []byte(*entry.Content)
	}
	tools, reason := classify(candidate{Kind: entry.Kind, Tool: entry.Tool, Name: entry.Name, Scope: entry.Scope, Path: entry.Path, Also: entry.Also, RunBy: entry.RunBy, Global: entry.Global, Plugin: entry.Plugin, Body: body})
	if reason != "" {
		appendRejected(findings, report, finding, reason)
		return nil
	}
	if entry.Kind != "skill" && body == nil && entry.SHA256 == "" {
		reason := "no content in the inventory"
		if entry.Error != "" {
			reason = entry.Error
		}
		appendRejected(findings, report, finding, reason)
		return nil
	}
	if entry.Kind == "rule" && entry.Tool == "Shared" && entry.Global && entry.Name == "RULES.md" && body != nil {
		preamble, parts := sections(body)
		if len(parts) > 0 {
			if strings.TrimSpace(string(preamble)) != "" {
				appendRejected(findings, report, finding, reasonPreamble)
			}
			for _, part := range parts {
				name := "RULES.md#" + part.Slug
				files := []catalog.File{{Path: part.Slug + ".md", Mode: 0o644, Content: part.Body}}
				key, _ := itemKey("rule", name, place{Global: true})
				ref, err := c.PutVersion(catalog.NewVersion{Key: key, Kind: "rule", Name: name, Description: part.Title, Tools: tools, Files: files,
					Origin: catalog.Origin{SourceID: src, Path: entry.Path, Workspace: "global"}})
				sectionFinding := finding
				sectionFinding.Part, sectionFinding.Name = part.Slug, name
				if err != nil {
					appendRejected(findings, report, sectionFinding, "rejected: "+err.Error())
					continue
				}
				sectionFinding.ItemID, sectionFinding.VersionID, sectionFinding.Digest = ref.ItemID, ref.VersionID, catalog.Digest(files)
				*findings = append(*findings, sectionFinding)
				report.add(ref)
			}
			return nil
		}
	}
	files, notes := inventoryFiles(snapshot.Schema, entry)
	if len(files) == 0 {
		appendRejected(findings, report, finding, "no content in the inventory")
		return nil
	}
	name := inventoryName(entry)
	placement, workspace := inventoryPlace(snapshot, rootRemote, entry)
	key, err := itemKey(entry.Kind, name, placement)
	if err != nil {
		appendRejected(findings, report, finding, err.Error())
		return nil
	}
	ref, err := c.PutVersion(catalog.NewVersion{Key: key, Kind: entry.Kind, Name: name, Description: describe(descriptionBody(files, body)), Tools: tools, Files: files, Notes: notes,
		Origin: catalog.Origin{SourceID: src, Path: entry.Path, Workspace: workspace, Remote: placement.Remote, RepoPath: placement.RelPath}})
	if err != nil {
		appendRejected(findings, report, finding, "rejected: "+err.Error())
		return nil
	}
	finding.ItemID, finding.VersionID, finding.Digest = ref.ItemID, ref.VersionID, catalog.Digest(files)
	*findings = append(*findings, finding)
	report.add(ref)
	return nil
}

func appendRejected(findings *[]catalog.Finding, report *Report, finding catalog.Finding, reason string) {
	finding.Reason = reason
	*findings = append(*findings, finding)
	report.skip(reason)
}

func inventoryFiles(schema string, entry scan.Entry) ([]catalog.File, []string) {
	if entry.Kind == "skill" {
		if schema == scan.Schema {
			return entryFiles(entry.Files)
		}
		if entry.Content == nil {
			if entry.SHA256 == "" {
				return nil, nil
			}
			return []catalog.File{{Path: "SKILL.md", Mode: 0o644, SHA: entry.SHA256, Size: entry.Size, Absent: true}}, []string{"SKILL.md only (schema 1 inventory)", "content not carried: SKILL.md"}
		}
		file := catalog.File{Path: "SKILL.md", Mode: 0o644, Content: []byte(*entry.Content), Redacted: entry.Redacted}
		if len(entry.Redacted) == 0 {
			file.SHA = entry.SHA256
		}
		return []catalog.File{file}, []string{"SKILL.md only (schema 1 inventory)"}
	}
	name := path.Base(entry.Path)
	if entry.Content == nil {
		return []catalog.File{{Path: name, Mode: 0o644, SHA: entry.SHA256, Size: entry.Size, Absent: true}}, []string{"content not carried: " + name}
	}
	file := catalog.File{Path: name, Mode: 0o644, Content: []byte(*entry.Content), Redacted: entry.Redacted}
	if len(entry.Redacted) == 0 {
		file.SHA = entry.SHA256
	}
	return []catalog.File{file}, nil
}

func entryFiles(files []scan.EntryFile) ([]catalog.File, []string) {
	var out []catalog.File
	var notes []string
	for _, file := range files {
		switch {
		case file.Content != nil:
			stored := catalog.File{Path: file.Path, Mode: file.Mode, Content: []byte(*file.Content), Link: file.Link, Redacted: file.Redacted}
			if len(file.Redacted) == 0 {
				stored.SHA = file.SHA256
			}
			out = append(out, stored)
		case file.Base64 != nil:
			body, err := base64.StdEncoding.DecodeString(*file.Base64)
			if err != nil {
				notes = append(notes, "undecodable on the source machine: "+file.Path)
				continue
			}
			out = append(out, catalog.File{Path: file.Path, Mode: file.Mode, Content: body, Link: file.Link, SHA: file.SHA256})
		case file.SHA256 != "":
			out = append(out, catalog.File{Path: file.Path, Mode: file.Mode, Link: file.Link, Absent: true, SHA: file.SHA256, Size: file.Size})
			notes = append(notes, "content not carried: "+file.Path)
		case file.Link != "":
			notes = append(notes, "link target missing on the source machine: "+file.Path)
		default:
			notes = append(notes, "unreadable on the source machine: "+file.Path)
		}
	}
	return out, notes
}

func inventoryName(entry scan.Entry) string {
	if entry.Tool == "Shared" && strings.Contains(entry.Path, "/runtime/") {
		return "runtime/" + entry.Name
	}
	return entry.Name
}

func inventoryPlace(snapshot scan.Snapshot, rootRemote map[string]string, entry scan.Entry) (place, string) {
	if entry.Global {
		return place{Global: true}, "global"
	}
	if entry.Scope == "" {
		return place{}, ""
	}
	remote, rel := "", ""
	if entry.Repo != nil && entry.Repo.Remote != "" {
		remote, rel = entry.Repo.Remote, entry.Repo.Path
	} else if entry.Kind == "memory" && strings.HasPrefix(entry.Path, snapshot.Homes["claude"]+"/projects/") {
		remote, rel = rootRemote[entry.Scope], memoryRelPath("", entry.Name)
	} else if strings.HasPrefix(entry.Path, entry.Scope+"/") {
		rel = strings.TrimPrefix(entry.Path, entry.Scope+"/")
	}
	if remote != "" {
		return place{Remote: remote, RelPath: rel}, remote
	}
	key := catalog.WorkspaceKey(entry.Scope, "")
	return place{WorkspaceKey: key, RelPath: rel}, key
}

func descriptionBody(files []catalog.File, fallback []byte) []byte {
	for _, file := range files {
		if file.Path == "SKILL.md" && !file.Absent {
			return file.Content
		}
	}
	return fallback
}
