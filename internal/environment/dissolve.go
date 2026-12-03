package environment

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"appraisal/internal/api"
	"appraisal/internal/catalog"
	"appraisal/internal/ingest"
	"github.com/Duro-Labs/project-appraisal/agent-inventory/scan"
)

type DissolveConfig struct {
	Repos []ingest.SetRepo
	Links []string
}

type RepoReport struct {
	Name, Dir, Branch               string
	Branches                        []string
	Listed                          int
	Unaccounted, Noise, WorkingTree []string
}

type DissolveReport struct {
	Repos  []RepoReport
	Result api.ActionResult
}

func DefaultDissolve(home, codexHome string) DissolveConfig {
	return DissolveConfig{Repos: ingest.DefaultSetRepos(home, codexHome), Links: []string{filepath.Join(codexHome, "AGENTS.md"), filepath.Join(codexHome, "rules")}}
}

func unaccounted(name, branch string, paths []string, found map[string]bool) (missing, noise []string) {
	missing, noise = []string{}, []string{}
	for _, path := range paths {
		if found[name+"@"+branch+":"+path] {
			continue
		}
		label := branch + ":" + path
		isNoise := false
		for _, part := range strings.Split(path, "/") {
			if scan.SkipInBundle(part) {
				isNoise = true
				break
			}
		}
		if isNoise {
			noise = append(noise, label)
		} else {
			missing = append(missing, label)
		}
	}
	return missing, noise
}

func (e *Env) Dissolve(cfg DissolveConfig, req api.ActionRequest) (DissolveReport, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := DissolveReport{Repos: []RepoReport{}}
	pl := &plan{action: "dissolve-sets", commands: []string{"refresh every set-repo branch in the catalog (database only)"}}
	for _, repo := range cfg.Repos {
		if _, target, ok := e.linkedOnTheWay(repo.Dir); ok {
			pl.refused = fmt.Sprintf("%s linked to %s: take over or unlink first", repo.Dir, target)
			out.Result, _ = e.finish(pl, api.ActionRequest{DryRun: true})
			return out, nil
		}
	}
	var present []ingest.SetRepo
	for _, repo := range cfg.Repos {
		info, err := os.Lstat(filepath.Join(repo.Dir, ".git"))
		if err != nil || !info.IsDir() {
			pl.warnings = append(pl.warnings, repo.Dir+" is not a git repo; nothing to dissolve")
			continue
		}
		present = append(present, repo)
	}
	if len(present) > 0 {
		if _, err := ingest.Branches(e.Catalog, present, e.Host); err != nil {
			return out, err
		}
	}
	var allMissing []string
	for _, repo := range present {
		r := RepoReport{Name: repo.Name, Dir: repo.Dir, Branches: []string{}, Unaccounted: []string{}, Noise: []string{}, WorkingTree: []string{}}
		branch, err := e.git(repo.Dir, "branch", "--show-current")
		if err != nil {
			return out, err
		}
		r.Branch = strings.TrimSpace(string(branch))
		refs, err := e.git(repo.Dir, "for-each-ref", "--format=%(refname:short)", "refs/heads")
		if err != nil {
			return out, err
		}
		for _, name := range strings.Split(strings.TrimSpace(string(refs)), "\n") {
			if name != "" {
				r.Branches = append(r.Branches, name)
			}
		}
		slices.Sort(r.Branches)
		for _, name := range r.Branches {
			body, err := e.git(repo.Dir, "ls-tree", "-r", "-z", "--name-only", name)
			if err != nil {
				return out, err
			}
			paths := []string{}
			for _, path := range strings.Split(strings.TrimSuffix(string(body), "\x00"), "\x00") {
				if path != "" {
					paths = append(paths, path)
				}
			}
			r.Listed += len(paths)
			src, err := e.Catalog.AddSource(catalog.Source{Kind: "branch", Label: repo.Name + "@" + name, Host: e.Host, Path: repo.Dir})
			if err != nil {
				return out, err
			}
			found, err := e.Catalog.FindingPaths(src)
			if err != nil {
				return out, err
			}
			missing, noise := unaccounted(repo.Name, name, paths, found)
			r.Unaccounted = append(r.Unaccounted, missing...)
			r.Noise = append(r.Noise, noise...)
			allMissing = append(allMissing, missing...)
		}
		status, err := e.git(repo.Dir, "status", "--porcelain=v1", "--untracked-files=all")
		if err != nil {
			return out, err
		}
		for _, line := range strings.Split(strings.TrimSuffix(string(status), "\n"), "\n") {
			if line != "" {
				r.WorkingTree = append(r.WorkingTree, line)
			}
		}
		out.Repos = append(out.Repos, r)
	}
	if len(allMissing) > 0 {
		count := len(allMissing)
		if count > 10 {
			allMissing = allMissing[:10]
		}
		pl.refused = fmt.Sprintf("%d branch files are not in the catalog: %s", count, strings.Join(allMissing, ", "))
		out.Result, _ = e.finish(pl, api.ActionRequest{DryRun: true})
		return out, nil
	}
	for _, link := range cfg.Links {
		info, err := os.Lstat(link)
		if err != nil || info.Mode()&os.ModeSymlink == 0 {
			continue
		}
		target, err := filepath.EvalSymlinks(link)
		if err != nil {
			return out, err
		}
		for _, repo := range present {
			if target == repo.Dir || strings.HasPrefix(target, repo.Dir+string(filepath.Separator)) {
				pl.ops = append(pl.ops, op{Kind: "copy_in", Path: link, Link: target, Detail: "replace the link with a copy of " + target})
				break
			}
		}
	}
	for _, repo := range present {
		pl.ops = append(pl.ops, op{Kind: "remove_tree", Path: filepath.Join(repo.Dir, ".git"), Detail: "set repo history; every branch file is in the catalog"})
	}
	res, err := e.finish(pl, req)
	out.Result = res
	return out, err
}

func (e *Env) linkedOnTheWay(dir string, stops ...string) (string, string, bool) {
	homes := append([]string{e.Homes.Claude, e.Homes.Codex, e.Homes.Cursor, e.Homes.Agents}, stops...)
	for p := dir; p != filepath.Dir(p) && !slices.Contains(homes, p); p = filepath.Dir(p) {
		if info, err := os.Lstat(p); err == nil && info.Mode()&os.ModeSymlink != 0 {
			target, err := filepath.EvalSymlinks(p)
			if err != nil {
				target, _ = os.Readlink(p)
			}
			return p, target, true
		}
	}
	return "", "", false
}
