package ingest

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"appraisal/internal/catalog"
	"github.com/Duro-Labs/project-appraisal/agent-inventory/scan"
)

type SetRepo struct{ Name, Dir, Tool, Layout string }

func DefaultSetRepos(home, codexHome string) []SetRepo {
	return []SetRepo{
		{Name: "codex-skills", Dir: filepath.Join(codexHome, "skills"), Tool: "Codex", Layout: "skills"},
		{Name: "claude-hooks", Dir: filepath.Join(home, ".agents", "claude-hooks"), Tool: "Claude", Layout: "hooks"},
		{Name: "codex-hooks", Dir: filepath.Join(home, ".agents", "codex-hooks"), Tool: "Codex", Layout: "hooks"},
		{Name: "codex-rules", Dir: filepath.Join(home, ".agents", "codex-rules"), Tool: "Codex", Layout: "rules"},
		{Name: "hermes-skills", Dir: filepath.Join(home, ".agents", "hermes-skills"), Tool: "Hermes", Layout: "skills"},
	}
}

type branchRun struct {
	c        *catalog.Catalog
	repo     SetRepo
	branch   string
	src      int64
	global   int64
	entries  map[string]treeEntry
	blobs    map[string][]byte
	findings []catalog.Finding
	bindings []catalog.HookBinding
	report   Report
}

func Branches(c *catalog.Catalog, repos []SetRepo, host string) (Report, error) {
	report := newReport()
	global, err := c.PutWorkspace(catalog.Workspace{Name: "Global"})
	if err != nil {
		return report, err
	}
	for _, repo := range repos {
		branches, err := localBranches(repo.Dir)
		if err != nil {
			report.skip("set repo missing or not a git repo: " + repo.Name)
			continue
		}
		for _, branch := range branches {
			part, err := ingestBranch(c, repo, branch, host, global)
			if err != nil {
				return report, fmt.Errorf("%s@%s: %w", repo.Name, branch, err)
			}
			report.SourceIDs = append(report.SourceIDs, part.SourceIDs...)
			report.Listed += part.Listed
			report.Ingested += part.Ingested
			report.NewItems += part.NewItems
			report.NewVersions += part.NewVersions
			report.Builtin += part.Builtin
			report.InlineHooks += part.InlineHooks
			for reason, count := range part.Skipped {
				report.Skipped[reason] += count
			}
		}
	}
	return report, nil
}

func ingestBranch(c *catalog.Catalog, repo SetRepo, branch, host string, global int64) (Report, error) {
	src, err := c.AddSource(catalog.Source{Kind: "branch", Label: repo.Name + "@" + branch, Host: host, Path: repo.Dir})
	if err != nil {
		return Report{}, err
	}
	entries, err := listTree(repo.Dir, branch)
	if err != nil {
		return Report{}, err
	}
	shas := make([]string, 0, len(entries))
	entryMap := make(map[string]treeEntry, len(entries))
	for _, entry := range entries {
		entryMap[entry.Path] = entry
		if entry.Type == "blob" {
			shas = append(shas, entry.SHA)
		}
	}
	blobs, err := readBlobs(repo.Dir, shas)
	if err != nil {
		return Report{}, err
	}
	run := &branchRun{c: c, repo: repo, branch: branch, src: src, global: global, entries: entryMap, blobs: blobs, report: newReport()}
	run.report.SourceIDs = []int64{src}
	run.report.Listed = len(entries)
	switch repo.Layout {
	case "skills":
		err = run.skills()
	case "hooks":
		err = run.hooks()
	case "rules":
		err = run.rules()
	default:
		err = fmt.Errorf("unknown set repo layout %q", repo.Layout)
	}
	if err != nil {
		return run.report, err
	}
	if err := c.ReplaceFindings(src, run.findings); err != nil {
		return run.report, err
	}
	if err := c.ReplaceHookBindings(src, run.bindings); err != nil {
		return run.report, err
	}
	return run.report, c.SetSourceCounts(src, run.report.Counts())
}

func (r *branchRun) label(name string) string { return r.repo.Name + "@" + r.branch + ":" + name }

func (r *branchRun) finding(name, kind, itemName string) catalog.Finding {
	return catalog.Finding{Path: r.label(name), WorkspaceID: r.global, Kind: kind, Tool: r.repo.Tool, Name: itemName}
}

func (r *branchRun) put(kind, name string, tools []string, files []catalog.File, notes []string, description, originPath string) (catalog.Ref, error) {
	key, err := itemKey(kind, name, place{Global: true})
	if err != nil {
		return catalog.Ref{}, err
	}
	ref, err := r.c.PutVersion(catalog.NewVersion{Key: key, Kind: kind, Name: name, Description: description, Tools: tools, Files: files, Notes: notes,
		Origin: catalog.Origin{SourceID: r.src, Path: originPath, Workspace: "global"}})
	if err == nil {
		r.report.add(ref)
	}
	return ref, err
}

func (r *branchRun) skip(finding catalog.Finding, reason string) {
	finding.Reason = reason
	r.findings = append(r.findings, finding)
	r.report.skip(reason)
}

func (r *branchRun) treeFile(entry treeEntry, rel string) (catalog.File, string) {
	if entry.Mode != "120000" {
		return catalog.File{Path: rel, Mode: gitMode(entry.Mode), Content: r.blobs[entry.SHA]}, ""
	}
	target := string(r.blobs[entry.SHA])
	resolved := path.Clean(path.Join(path.Dir(entry.Path), target))
	if !path.IsAbs(target) && resolved != ".." && !strings.HasPrefix(resolved, "../") {
		if targetEntry, ok := r.entries[resolved]; ok && targetEntry.Mode != "120000" {
			return catalog.File{Path: rel, Mode: gitMode(targetEntry.Mode), Content: r.blobs[targetEntry.SHA], Link: target}, ""
		}
	}
	if filepath.IsAbs(target) {
		file, err := diskFile(rel, target)
		if err == nil {
			file.Link = target
			return file, ""
		}
	}
	return catalog.File{}, "link target missing: " + rel + " -> " + target
}

func (r *branchRun) skills() error {
	folders := map[string]bool{}
	for name := range r.entries {
		if path.Base(name) == "SKILL.md" && len(strings.Split(path.Dir(name), "/")) <= 3 {
			folders[path.Dir(name)] = true
		}
	}
	paths := make([]string, 0, len(r.entries))
	for name := range r.entries {
		paths = append(paths, name)
	}
	slices.Sort(paths)
	owned := map[string][]treeEntry{}
	for _, name := range paths {
		entry := r.entries[name]
		if skipBranchPath(name) {
			continue
		}
		owner := ""
		for folder := range folders {
			if strings.HasPrefix(name, folder+"/") && len(folder) > len(owner) {
				owner = folder
			}
		}
		if owner != "" {
			owned[owner] = append(owned[owner], entry)
			continue
		}
		finding := r.finding(name, "file", path.Base(name))
		if entry.Mode == "120000" && !strings.Contains(name, "/") {
			target := string(r.blobs[entry.SHA])
			if !filepath.IsAbs(target) {
				target = filepath.Join(r.repo.Dir, target)
			}
			skillMD := filepath.Join(target, "SKILL.md")
			if _, err := os.Stat(skillMD); err == nil {
				files, notes, err := SkillFiles(skillMD)
				if err != nil || len(files) == 0 {
					r.skip(finding, "unreadable: linked skill")
					continue
				}
				var body []byte
				for _, file := range files {
					if file.Path == "SKILL.md" {
						body = file.Content
					}
				}
				notes = append(notes, "read from the link target on disk: "+target)
				ref, err := r.put("skill", name, slices.Clone(skillTools), files, notes, describe(body), r.label(name))
				if err != nil {
					return err
				}
				finding.Kind, finding.ItemID, finding.VersionID, finding.Digest = "skill", ref.ItemID, ref.VersionID, catalog.Digest(files)
				r.findings = append(r.findings, finding)
				continue
			}
		}
		r.skip(finding, "not part of a skill")
	}
	for folder, entries := range owned {
		if strings.HasPrefix(folder, ".system/") {
			for _, entry := range entries {
				finding := r.finding(entry.Path, "skill", path.Base(folder))
				finding.Builtin = r.repo.Tool
				r.findings = append(r.findings, finding)
				r.report.Builtin++
			}
			continue
		}
		var files []catalog.File
		var notes []string
		var body []byte
		for _, entry := range entries {
			file, note := r.treeFile(entry, strings.TrimPrefix(entry.Path, folder+"/"))
			if note != "" {
				notes = append(notes, note)
				continue
			}
			files = append(files, file)
			if file.Path == "SKILL.md" {
				body = file.Content
			}
		}
		if len(files) == 0 {
			for _, entry := range entries {
				r.skip(r.finding(entry.Path, "skill", path.Base(folder)), "unreadable: skill has no readable files")
			}
			continue
		}
		name := path.Base(folder)
		ref, err := r.put("skill", name, slices.Clone(skillTools), files, notes, describe(body), r.label(folder+"/SKILL.md"))
		if err != nil {
			return err
		}
		for _, entry := range entries {
			finding := r.finding(entry.Path, "skill", name)
			finding.ItemID, finding.VersionID, finding.Digest = ref.ItemID, ref.VersionID, catalog.Digest(files)
			r.findings = append(r.findings, finding)
		}
	}
	return nil
}

func skipBranchPath(name string) bool {
	for _, part := range strings.Split(name, "/") {
		if scan.SkipInBundle(part) {
			return true
		}
	}
	return false
}

func (r *branchRun) hooks() error {
	seenScripts := map[string]catalog.Ref{}
	for name, entry := range r.entries {
		if name != "hooks.json" {
			r.skip(r.finding(name, "file", path.Base(name)), "not an item")
			continue
		}
		r.skip(r.finding(name, "hook", name), reasonHookConfig)
		for _, hook := range scan.HookEntries(r.repo.Tool, filepath.Join(r.repo.Dir, name), r.blobs[entry.SHA]) {
			if len(hook.Scripts) == 0 {
				if missingScriptField(hook.Command) {
					r.report.skip("script named by a set branch is not on disk")
				} else {
					r.report.InlineHooks++
				}
			}
			for _, script := range hook.Scripts {
				ref, seen := seenScripts[script]
				if !seen {
					file, err := diskFile(filepath.Base(script), script)
					if err != nil {
						r.report.skip("script named by a set branch is not on disk")
						continue
					}
					ref, err = r.put("hook", filepath.Base(script), []string{r.repo.Tool}, []catalog.File{file}, nil, "", script)
					if err != nil {
						return err
					}
					seenScripts[script] = ref
				}
				r.bindings = append(r.bindings, catalog.HookBinding{ItemID: ref.ItemID, Tool: r.repo.Tool, Workspace: "global", Config: r.label(name), Event: hook.Event, Matcher: hook.Matcher, Entry: string(hook.Entry)})
			}
		}
	}
	return nil
}

func missingScriptField(command string) bool {
	for _, field := range strings.Fields(command) {
		field = strings.Trim(field, `'"`)
		if scan.HookFile(filepath.Base(field)) && (filepath.IsAbs(field) || strings.HasPrefix(field, "~/")) {
			return true
		}
	}
	return false
}

func (r *branchRun) rules() error {
	for name, entry := range r.entries {
		base := path.Base(name)
		finding := r.finding(name, "rule", base)
		if name != "AGENTS.md" && !(strings.HasPrefix(name, "rules/") && strings.HasSuffix(name, ".rules")) {
			r.skip(finding, "not an item")
			continue
		}
		body := r.blobs[entry.SHA]
		tools, reason := classify(candidate{Kind: "rule", Tool: r.repo.Tool, Name: base, Path: name, Global: true, Body: body})
		if reason != "" {
			r.skip(finding, reason)
			continue
		}
		files := []catalog.File{{Path: base, Mode: gitMode(entry.Mode), Content: body}}
		ref, err := r.put("rule", base, tools, files, nil, describe(body), r.label(name))
		if err != nil {
			return err
		}
		finding.ItemID, finding.VersionID, finding.Digest = ref.ItemID, ref.VersionID, catalog.Digest(files)
		r.findings = append(r.findings, finding)
	}
	return nil
}
