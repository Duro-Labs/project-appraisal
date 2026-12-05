package ingest

import (
	"bytes"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"appraisal/internal/catalog"
	"appraisal/internal/envfs"
	"github.com/Duro-Labs/project-appraisal/agent-inventory/scan"
)

const reasonGoneFolder = "memory of a folder that no longer exists"

type LocalConfig struct {
	Scan scan.Config
	Host string
}

type wsRef struct {
	id                int64
	key, remote, root string
	unresolved        string
}

type local struct {
	c          *catalog.Catalog
	cfg        LocalConfig
	src        int64
	global     wsRef
	workspaces map[string]wsRef
	findings   []catalog.Finding
	scripts    map[string]int64
	report     Report
}

func Scan(c *catalog.Catalog, cfg LocalConfig) (Report, error) {
	src, err := c.AddSource(catalog.Source{Kind: "scan", Label: "this machine", Host: cfg.Host})
	if err != nil {
		return Report{}, err
	}
	l := &local{c: c, cfg: cfg, src: src, workspaces: map[string]wsRef{}, scripts: map[string]int64{}, report: newReport()}
	l.report.SourceIDs = []int64{src}
	globalID, err := c.PutWorkspace(catalog.Workspace{Name: "Global"})
	if err != nil {
		return l.report, err
	}
	l.global = wsRef{id: globalID, key: catalog.WorkspaceKey("", "")}
	for _, dir := range cfg.Scan.Workspaces {
		if _, err := l.workspace(dir, filepath.Join(dir, "_")); err != nil {
			return l.report, err
		}
	}
	sc := cfg.Scan
	sc.KeepCopies = true
	listed, err := scan.List(sc)
	if err != nil {
		return l.report, err
	}
	l.report.Listed = len(listed)
	for _, item := range listed {
		if err := l.ingest(item); err != nil {
			return l.report, fmt.Errorf("%s: %w", item.Path, err)
		}
	}
	if err := l.plugins(); err != nil {
		return l.report, err
	}
	if err := l.bindings(listed); err != nil {
		return l.report, err
	}
	if err := covers(listed, l.findings); err != nil {
		return l.report, err
	}
	if err := c.ReplaceFindings(src, l.findings); err != nil {
		return l.report, err
	}
	return l.report, c.SetSourceCounts(src, l.report.Counts())
}

func covers(listed []scan.Item, findings []catalog.Finding) error {
	seen := map[string]bool{}
	for _, finding := range findings {
		seen[finding.Path] = true
	}
	for _, item := range listed {
		if !seen[item.Path] {
			return fmt.Errorf("scan listed %s but recorded no finding for it", item.Path)
		}
	}
	return nil
}

func (l *local) ingest(item scan.Item) error {
	ws, anchor := l.place(item)
	base := catalog.Finding{Path: item.Path, WorkspaceID: ws.id, Kind: item.Kind, Tool: item.Provider, Name: item.Name, Builtin: item.Builtin}
	skip := func(reason string) error {
		base.Reason = reason
		l.findings = append(l.findings, base)
		l.report.skip(reason)
		return nil
	}
	if item.Builtin != "" {
		l.findings = append(l.findings, base)
		l.report.Builtin++
		return nil
	}
	if ws.unresolved != "" {
		return skip(ws.unresolved)
	}
	var body []byte
	if item.Kind != "skill" && item.Size <= MaxBlob {
		var err error
		body, err = os.ReadFile(item.Path)
		if err != nil {
			return skip("unreadable: " + err.Error())
		}
	}
	if item.Kind == "rule" && body != nil {
		var err error
		body, err = stripManagedRuleBlocks(body)
		if err != nil {
			return skip("unreadable: " + err.Error())
		}
	}
	tools, reason := classify(candidate{Kind: item.Kind, Tool: item.Provider, Name: item.Name, Scope: item.Scope, Path: item.Path, Also: item.Also, RunBy: item.RunBy, Global: item.Global, Plugin: item.Plugin, Body: body})
	if reason != "" {
		return skip(reason)
	}
	if item.Kind == "rule" && item.Provider == "Shared" && item.Global && item.Name == "RULES.md" && body != nil {
		if handled, err := l.sectioned(item, base, body, tools); handled || err != nil {
			return err
		}
	}
	var files []catalog.File
	var notes []string
	if item.Kind == "skill" {
		var err error
		files, notes, err = SkillFiles(item.Path)
		if err != nil {
			return skip("unreadable: " + err.Error())
		}
		if len(files) == 0 {
			return skip("unreadable: skill has no readable files")
		}
		for _, file := range files {
			if file.Path == "SKILL.md" && !file.Absent {
				body = file.Content
				break
			}
		}
	} else {
		file, err := diskFile(item.Name, item.Path)
		if err != nil {
			return skip("unreadable: " + err.Error())
		}
		if item.Kind == "rule" && body != nil {
			file.Content = body
		}
		files = []catalog.File{file}
	}
	name := itemName(item)
	p := l.placeOf(item, ws, anchor)
	key, err := itemKey(item.Kind, name, p)
	if err != nil {
		return skip(err.Error())
	}
	ref, err := l.c.PutVersion(catalog.NewVersion{Key: key, Kind: item.Kind, Name: name, Description: describe(body), Tools: tools, Files: files, Notes: notes,
		Origin: catalog.Origin{SourceID: l.src, Path: item.Path, Workspace: ws.key, Remote: ws.remote, RepoPath: p.RelPath}})
	if err != nil {
		return err
	}
	base.ItemID, base.VersionID, base.Digest = ref.ItemID, ref.VersionID, catalog.Digest(files)
	l.findings = append(l.findings, base)
	l.report.add(ref)
	if item.Kind == "hook" {
		if canonical, err := filepath.EvalSymlinks(item.Path); err == nil {
			l.scripts[canonical] = ref.ItemID
		}
	}
	return nil
}

func stripManagedRuleBlocks(body []byte) ([]byte, error) {
	if !bytes.Contains(body, []byte("<!-- appraisal:item")) && !bytes.Contains(body, []byte("<!-- /appraisal:item")) {
		return body, nil
	}
	doc, err := envfs.ParseBlocks(body)
	if err != nil {
		return nil, err
	}
	if len(doc.Blocks) == 0 {
		return body, nil
	}
	out := make([]byte, 0, len(body))
	start := 0
	for _, block := range doc.Blocks {
		out = append(out, body[start:block.Start]...)
		start = block.End
	}
	return append(out, body[start:]...), nil
}

func (l *local) sectioned(item scan.Item, base catalog.Finding, body []byte, tools []string) (bool, error) {
	preamble, parts := sections(body)
	if len(parts) == 0 {
		return false, nil
	}
	if len(strings.TrimSpace(string(preamble))) > 0 {
		finding := base
		finding.Reason = reasonPreamble
		l.findings = append(l.findings, finding)
		l.report.skip(reasonPreamble)
	}
	info, err := os.Stat(item.Path)
	if err != nil {
		return true, err
	}
	for _, part := range parts {
		files := []catalog.File{{Path: part.Slug + ".md", Mode: uint32(info.Mode().Perm()), Content: part.Body}}
		name := "RULES.md#" + part.Slug
		key, err := itemKey("rule", name, place{Global: true})
		if err != nil {
			return true, err
		}
		ref, err := l.c.PutVersion(catalog.NewVersion{Key: key, Kind: "rule", Name: name, Description: part.Title, Tools: tools, Files: files,
			Origin: catalog.Origin{SourceID: l.src, Path: item.Path, Workspace: l.global.key}})
		if err != nil {
			return true, err
		}
		finding := base
		finding.Part, finding.Name = part.Slug, name
		finding.ItemID, finding.VersionID, finding.Digest = ref.ItemID, ref.VersionID, catalog.Digest(files)
		l.findings = append(l.findings, finding)
		l.report.add(ref)
	}
	return true, nil
}

func itemName(item scan.Item) string {
	if item.Provider == "Shared" && filepath.Base(filepath.Dir(item.Path)) == "runtime" {
		return "runtime/" + item.Name
	}
	return item.Name
}

func (l *local) place(item scan.Item) (wsRef, string) {
	if item.Global {
		return l.global, item.Path
	}
	scope, anchor := item.Scope, item.Path
	if item.Kind == "memory" && l.cfg.Scan.ClaudeHome != "" && strings.HasPrefix(item.Path, filepath.Join(l.cfg.Scan.ClaudeHome, "projects")+string(filepath.Separator)) {
		if !filepath.IsAbs(scope) {
			if scope = scan.ResolveProjectName(scope); scope == "" {
				return wsRef{unresolved: reasonGoneFolder}, item.Path
			}
		}
		anchor = filepath.Join(scope, ".claude", "memory", item.Name)
	}
	if !filepath.IsAbs(scope) {
		return wsRef{}, anchor
	}
	ws, err := l.workspace(scope, anchor)
	if err != nil {
		return wsRef{unresolved: "workspace: " + err.Error()}, anchor
	}
	return ws, anchor
}

func (l *local) workspace(scopeDir, anchor string) (wsRef, error) {
	root, remote := scopeDir, ""
	if checkoutRoot, common, ok := scan.Checkout(anchor); ok {
		root, remote = checkoutRoot, scan.OriginRemote(common)
	}
	if ws, ok := l.workspaces[root]; ok {
		return ws, nil
	}
	name := filepath.Base(root)
	if remote != "" {
		name = path.Base(remote)
	}
	id, err := l.c.PutWorkspace(catalog.Workspace{Path: root, Remote: remote, Name: name})
	if err != nil {
		return wsRef{}, err
	}
	ws := wsRef{id: id, key: catalog.WorkspaceKey(root, remote), remote: remote, root: root}
	l.workspaces[root] = ws
	return ws, nil
}

func (l *local) placeOf(item scan.Item, ws wsRef, anchor string) place {
	if item.Global {
		return place{Global: true}
	}
	rel, err := filepath.Rel(ws.root, anchor)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return place{}
	}
	p := place{RelPath: filepath.ToSlash(rel)}
	if ws.remote != "" {
		p.Remote = ws.remote
	} else {
		p.WorkspaceKey = ws.key
	}
	return p
}
