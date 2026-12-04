package scan

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type checkout struct {
	common, root string
	main         bool
}

// collapseCopies keeps one item per identical file across checkouts of the same repo.
func collapseCopies(items map[string]Item) {
	cache := map[string]*checkout{}
	groups := map[string][]string{}
	for canonical, item := range items {
		repo := checkoutOf(item.Path, cache)
		if repo == nil || item.Hash == "" {
			continue
		}
		rel, err := filepath.Rel(repo.root, item.Path)
		if err != nil {
			continue
		}
		key := repo.common + "\x00" + rel + "\x00" + item.Hash
		groups[key] = append(groups[key], canonical)
	}
	for _, members := range groups {
		if len(members) < 2 {
			continue
		}
		slices.SortFunc(members, func(a, b string) int {
			aMain, bMain := checkoutOf(items[a].Path, cache).main, checkoutOf(items[b].Path, cache).main
			if aMain != bMain {
				if aMain {
					return -1
				}
				return 1
			}
			return strings.Compare(items[a].Path, items[b].Path)
		})
		keep := items[members[0]]
		for _, canonical := range members[1:] {
			copy := items[canonical]
			keep.Copies = append(keep.Copies, copy.Path)
			for _, provider := range append([]string{copy.Provider}, copy.Also...) {
				if provider != keep.Provider && !slices.Contains(keep.Also, provider) {
					keep.Also = append(keep.Also, provider)
				}
			}
			delete(items, canonical)
		}
		items[members[0]] = keep
	}
}

// checkoutOf finds the git checkout holding path: a main checkout has a .git directory, a linked worktree a .git file.
func checkoutOf(path string, cache map[string]*checkout) *checkout {
	var visited []string
	var found *checkout
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		if repo, ok := cache[dir]; ok {
			found = repo
			break
		}
		visited = append(visited, dir)
		if repo := gitCheckout(dir); repo != nil {
			found = repo
			break
		}
		if dir == filepath.Dir(dir) {
			break
		}
	}
	for _, dir := range visited {
		cache[dir] = found
	}
	return found
}

func gitCheckout(dir string) *checkout {
	dotGit := filepath.Join(dir, ".git")
	info, err := os.Stat(dotGit)
	if err != nil {
		return nil
	}
	if info.IsDir() {
		return &checkout{common: canonicalDir(dotGit), root: dir, main: true}
	}
	body, err := os.ReadFile(dotGit)
	if err != nil {
		return nil
	}
	gitdir, ok := strings.CutPrefix(strings.TrimSpace(string(body)), "gitdir:")
	if !ok {
		return nil
	}
	gitdir = strings.TrimSpace(gitdir)
	if !filepath.IsAbs(gitdir) {
		gitdir = filepath.Join(dir, gitdir)
	}
	common := filepath.Dir(filepath.Dir(gitdir))
	if rel, err := os.ReadFile(filepath.Join(gitdir, "commondir")); err == nil {
		common = strings.TrimSpace(string(rel))
		if !filepath.IsAbs(common) {
			common = filepath.Join(gitdir, common)
		}
	}
	return &checkout{common: canonicalDir(common), root: dir}
}

// Checkout reports the git checkout holding path: its root and the repo's shared .git directory.
func Checkout(path string) (root, gitCommon string, ok bool) {
	repo := checkoutOf(path, map[string]*checkout{})
	if repo == nil {
		return "", "", false
	}
	return repo.root, repo.common, true
}

func canonicalDir(dir string) string {
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		return resolved
	}
	return filepath.Clean(dir)
}
