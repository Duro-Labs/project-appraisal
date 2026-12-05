package environment

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"appraisal/internal/catalog"
	"appraisal/internal/envfs"
	"appraisal/internal/locations"

	"github.com/Duro-Labs/project-appraisal/agent-inventory/scan"
)

type root struct {
	loc       locations.Location
	base, dir string
	workspace string
	gitCommon string
	pattern   string
	file      bool
}

type entry struct {
	path string
	typ  string
	file catalog.File
	root *root
}

type projector struct {
	e          *Env
	pl         *plan
	refusals   []string
	exists     map[string]fs.FileInfo
	manifest   map[string]catalog.Projection
	desired    map[string]*entry
	placement  catalog.Placement
	itemName   string
	ownerNames map[int64]string
}

func (pr *projector) refuse(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if !slices.Contains(pr.refusals, msg) {
		pr.refusals = append(pr.refusals, msg)
	}
}

func (pr *projector) lstat(path string) (fs.FileInfo, error) {
	if info, ok := pr.exists[path]; ok {
		return info, nil
	}
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		pr.exists[path] = nil
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	pr.exists[path] = info
	return info, nil
}

func validName(name string) bool {
	if name == "" || strings.ContainsAny(name, `/\*?[]`) || strings.Contains(name, "..") || strings.ContainsAny(name[:1], ".!#") {
		return false
	}
	return !strings.ContainsFunc(name, func(r rune) bool { return r < 0x20 || r == 0x7f })
}

func templateOf(l locations.Location) (prefix, rest string) {
	prefix, rest, _ = strings.Cut(l.Dir, "/")
	return prefix, filepath.FromSlash(rest)
}

func homeOf(l locations.Location, h locations.Homes) string {
	prefix, _ := templateOf(l)
	return map[string]string{"{claude}": h.Claude, "{codex}": h.Codex, "{cursor}": h.Cursor, "{agents}": h.Agents}[prefix]
}

func modeClass(mode uint32) bool { return mode&0o111 != 0 }

func depth(path string) int { return strings.Count(path, string(filepath.Separator)) }

func (e *Env) project(action string, item catalog.ItemInfo, ws catalog.WorkspaceInfo, p catalog.Placement, activate bool, opts options) (*plan, error) {
	pr := &projector{
		e:          e,
		pl:         &plan{action: action, overwriteDrift: opts.overwriteDrift, files: opts.files, keys: []catalog.PlacementKey{{ItemID: item.ID, WorkspaceID: ws.ID}}},
		exists:     map[string]fs.FileInfo{},
		manifest:   map[string]catalog.Projection{},
		desired:    map[string]*entry{},
		placement:  p,
		itemName:   item.Name,
		ownerNames: map[int64]string{},
	}
	var rows []catalog.Projection
	var current []catalog.Exclude
	if p.ID != 0 {
		var err error
		if rows, err = e.Catalog.Projections(p.ID); err != nil {
			return nil, err
		}
		if current, err = e.Catalog.Excludes(p.ID); err != nil {
			return nil, err
		}
	}
	for _, r := range rows {
		pr.manifest[r.Path] = r
	}
	var roots []*root
	if activate {
		var err error
		if roots, err = pr.roots(item, ws); err != nil {
			return nil, err
		}
		if len(pr.refusals) > 0 {
			pr.pl.refused = strings.Join(pr.refusals, "; ")
			return pr.pl, nil
		}
	}
	if err := pr.desire(roots); err != nil {
		return nil, err
	}
	if err := pr.checkManifest(rows); err != nil {
		return nil, err
	}
	if len(pr.refusals) > 0 {
		pr.pl.refused = strings.Join(pr.refusals, "; ")
		return pr.pl, nil
	}
	if err := pr.checkOwners(); err != nil {
		return nil, err
	}
	if err := pr.checkTracked(roots); err != nil {
		return nil, err
	}
	if len(pr.refusals) > 0 {
		pr.pl.refused = strings.Join(pr.refusals, "; ")
		return pr.pl, nil
	}
	if err := pr.ops(rows); err != nil {
		return nil, err
	}
	if len(pr.refusals) > 0 {
		pr.pl.refused = strings.Join(pr.refusals, "; ")
		return pr.pl, nil
	}
	excludes, err := pr.excludes(roots, current)
	if err != nil {
		return nil, err
	}
	change := catalog.PlacementChange{Placement: p, Excludes: excludes}
	for _, path := range slices.Sorted(maps.Keys(pr.desired)) {
		d := pr.desired[path]
		row := catalog.Projection{Path: path, Root: d.root.dir, Location: d.root.loc.ID, Type: d.typ}
		if d.typ != "dir" {
			row.SHA, row.Mode, row.Link = d.file.SHA, d.file.Mode, d.file.Link
		}
		change.Projections = append(change.Projections, row)
	}
	pr.pl.commit = func() error {
		_, err := e.Catalog.SavePlacement(change)
		return err
	}
	pr.pl.placement = &change
	return pr.pl, nil
}

func (pr *projector) roots(item catalog.ItemInfo, ws catalog.WorkspaceInfo) ([]*root, error) {
	e, p := pr.e, pr.placement
	fileRule := item.Kind == "rule" && strings.HasSuffix(item.Name, ".mdc")
	if item.Kind != "skill" && !fileRule {
		pr.refuse("only skills are projected in this phase")
		return nil, nil
	}
	if !validName(item.Name) {
		pr.refuse("item name %q cannot be used as a target name", item.Name)
		return nil, nil
	}
	for _, tool := range p.Tools {
		if !slices.Contains(item.Tools, tool) {
			pr.refuse("%s is not written for %s", item.Name, tool)
		}
	}
	if len(pr.refusals) > 0 {
		return nil, nil
	}
	files := pr.pl.files
	if files == nil {
		var err error
		files, err = e.Catalog.VersionFiles(p.VersionID)
		if err != nil {
			return nil, err
		}
	}
	if fileRule && (len(files) != 1 || files[0].Path != item.Name) {
		pr.refuse("%s must have one file named %s", item.Name, item.Name)
		return nil, nil
	}
	var absent, redacted, outside []string
	for _, f := range files {
		switch {
		case f.Absent:
			absent = append(absent, f.Path)
		case len(f.Redacted) > 0:
			redacted = append(redacted, f.Path)
		case !filepath.IsLocal(filepath.FromSlash(f.Path)):
			outside = append(outside, f.Path)
		}
	}
	if len(absent) > 0 {
		pr.refuse("content of %s is not stored; choose another version or re-scan the machine that has it", strings.Join(absent, ", "))
	}
	if len(redacted) > 0 {
		pr.refuse("%s are redacted", strings.Join(redacted, ", "))
	}
	if len(outside) > 0 {
		pr.refuse("%s would land outside the skill folder", strings.Join(outside, ", "))
	}
	if len(pr.refusals) > 0 {
		return nil, nil
	}
	scope := "project"
	if ws.Global {
		scope = "global"
	}
	kind := "skill"
	if fileRule {
		kind = "rule"
	}
	choice, err := e.Table.Choose(kind, scope, p.Tools)
	if err != nil {
		pr.refuse("%s", err.Error())
		return nil, nil
	}
	for _, loc := range choice.Locations {
		if !loc.Confirmed {
			pr.refuse("location %s is not confirmed by the live probe", loc.ID)
		}
	}
	if len(pr.refusals) > 0 {
		return nil, nil
	}
	if len(choice.Extra) > 0 {
		pr.pl.warnings = append(pr.pl.warnings, fmt.Sprintf("also reaches %s: no location reaches only the requested tools", strings.Join(choice.Extra, ", ")))
	}
	var roots []*root
	if ws.Global {
		for _, loc := range choice.Locations {
			home := homeOf(loc, e.Homes)
			if _, err := os.Stat(home); err != nil {
				pr.refuse("%s does not exist", home)
				continue
			}
			dir := loc.Resolve(e.Homes, "")
			if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
				pr.refuse("%s is still a git set repo; dissolve the sets first", dir)
				continue
			}
			roots = append(roots, &root{loc: loc, base: home, dir: filepath.Join(dir, item.Name), file: fileRule})
		}
	} else {
		for _, path := range slices.Sorted(slices.Values(ws.Paths)) {
			if info, err := os.Stat(path); err != nil || !info.IsDir() {
				pr.pl.warnings = append(pr.pl.warnings, fmt.Sprintf("workspace path %s is missing; skipped", path))
				continue
			}
			for _, loc := range choice.Locations {
				roots = append(roots, &root{loc: loc, base: path, workspace: path, dir: filepath.Join(loc.Resolve(e.Homes, path), item.Name), file: fileRule})
			}
		}
	}
	for _, r := range roots {
		for _, f := range files {
			target := filepath.Join(r.dir, filepath.FromSlash(f.Path))
			if r.file {
				target = r.dir
			}
			d := &entry{path: target, typ: "file", file: f, root: r}
			if f.Link != "" {
				d.typ = "link"
			}
			pr.desired[d.path] = d
		}
	}
	return roots, nil
}

func (pr *projector) walk(base, dir string, visit func(d string, info fs.FileInfo)) error {
	rel, err := filepath.Rel(base, dir)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return err
	}
	d := base
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		d = filepath.Join(d, part)
		info, err := pr.lstat(d)
		if err != nil {
			return err
		}
		if info != nil && info.Mode()&os.ModeSymlink != 0 {
			target, _ := os.Readlink(d)
			pr.refuse("%s linked to %s: take over or unlink first", d, target)
			return nil
		}
		if info != nil && !info.IsDir() {
			pr.refuse("%s is not a folder", d)
			return nil
		}
		visit(d, info)
	}
	return nil
}

func (pr *projector) desire(roots []*root) error {
	for _, r := range roots {
		path := r.dir
		if r.file {
			path = filepath.Dir(path)
		}
		if err := pr.walk(r.base, path, func(string, fs.FileInfo) {}); err != nil {
			return err
		}
	}
	files := slices.Collect(maps.Values(pr.desired))
	for _, f := range files {
		missing := false
		err := pr.walk(f.root.base, filepath.Dir(f.path), func(d string, info fs.FileInfo) {
			missing = missing || info == nil
			row, recorded := pr.manifest[d]
			if missing || (recorded && row.Type == "dir") {
				if _, ok := pr.desired[d]; !ok {
					pr.desired[d] = &entry{path: d, typ: "dir", root: f.root}
				}
			}
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func (pr *projector) manifestBase(row catalog.Projection) (string, bool) {
	for _, loc := range pr.e.Table.Locations {
		if loc.ID != row.Location {
			continue
		}
		_, rest := templateOf(loc)
		suffix := string(filepath.Separator) + filepath.Join(rest, pr.itemName)
		if base, ok := strings.CutSuffix(row.Root, suffix); ok {
			return base, true
		}
		pr.refuse("%s is not under location %s", row.Root, row.Location)
		return "", false
	}
	pr.refuse("location %s not in the location table", row.Location)
	return "", false
}

func (pr *projector) checkManifest(rows []catalog.Projection) error {
	for _, row := range rows {
		if row.Type == "dir" {
			info, err := pr.lstat(row.Path)
			if err != nil {
				return err
			}
			if info != nil && !info.IsDir() {
				pr.refuse("%s %s", row.Path, driftRefusal)
				return nil
			}
		}
		if _, ok := pr.desired[row.Path]; ok {
			continue
		}
		target := filepath.Dir(row.Path)
		if row.Type == "dir" {
			target = row.Path
		}
		base, ok := pr.manifestBase(row)
		if !ok {
			continue
		}
		if err := pr.walk(base, target, func(string, fs.FileInfo) {}); err != nil {
			return err
		}
	}
	return nil
}

func (pr *projector) checkOwners() error {
	for _, path := range slices.Sorted(maps.Keys(pr.desired)) {
		row, err := pr.e.Catalog.ProjectionAt(path)
		if errors.Is(err, catalog.ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		if row.PlacementID == pr.placement.ID {
			continue
		}
		name, ok := pr.ownerNames[row.PlacementID]
		if !ok {
			owner, err := pr.e.Catalog.PlacementByID(row.PlacementID)
			if err != nil {
				return err
			}
			info, err := pr.e.Catalog.ItemInfo(owner.ItemID)
			if err != nil {
				return err
			}
			name = info.Name
			pr.ownerNames[row.PlacementID] = name
		}
		pr.refuse("%s is already projected by %s", path, name)
	}
	return nil
}

func (pr *projector) checkTracked(roots []*root) error {
	for _, r := range roots {
		if r.workspace == "" {
			continue
		}
		checkout, gitCommon, ok := scan.Checkout(r.dir)
		if !ok {
			continue
		}
		rel, err := filepath.Rel(checkout, r.dir)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		out, err := pr.e.git(checkout, "ls-files", "--", rel)
		if err != nil {
			return fmt.Errorf("git ls-files in %s: %w", checkout, err)
		}
		if strings.TrimSpace(string(out)) != "" {
			pr.refuse("%s is tracked in git in %s", rel, r.workspace)
			continue
		}
		r.gitCommon, r.pattern = gitCommon, "/"+rel+"/"
		if r.file {
			r.pattern = "/" + rel
		}
	}
	return nil
}

const driftRefusal = "changed since it was written: adopt or revert the drift first"

func drifted(st envfs.State, typ, sha string, mode uint32, link string) bool {
	switch typ {
	case "link":
		return st.Type != "link" || st.Link != link
	case "file":
		return st.Type != "file" || st.SHA != sha || modeClass(st.Mode) != modeClass(mode)
	}
	return st.Type != typ
}

func (pr *projector) ops(rows []catalog.Projection) error {
	var dirs []catalog.Projection
	for _, row := range rows {
		if _, ok := pr.desired[row.Path]; ok {
			continue
		}
		if row.Type == "dir" {
			dirs = append(dirs, row)
			continue
		}
		st, err := envfs.Stat(row.Path)
		if err != nil {
			return err
		}
		if st.Type == "absent" {
			continue
		}
		o := op{Kind: "remove", Path: row.Path}
		if drifted(st, row.Type, row.SHA, row.Mode, row.Link) {
			if !pr.pl.overwriteDrift {
				pr.refuse("%s %s", row.Path, driftRefusal)
				continue
			}
			o.Detail = "drifted: backed up"
		}
		pr.pl.ops = append(pr.pl.ops, o)
	}
	slices.SortFunc(dirs, func(a, b catalog.Projection) int {
		if da, db := depth(a.Path), depth(b.Path); da != db {
			return db - da
		}
		return strings.Compare(b.Path, a.Path)
	})
	for _, row := range dirs {
		info, err := pr.lstat(row.Path)
		if err != nil {
			return err
		}
		if info != nil {
			pr.pl.ops = append(pr.pl.ops, op{Kind: "rmdir", Path: row.Path})
		}
	}
	var mkdirs, files []*entry
	for _, d := range pr.desired {
		if d.typ == "dir" {
			mkdirs = append(mkdirs, d)
		} else {
			files = append(files, d)
		}
	}
	slices.SortFunc(mkdirs, func(a, b *entry) int {
		if da, db := depth(a.path), depth(b.path); da != db {
			return da - db
		}
		return strings.Compare(a.path, b.path)
	})
	for _, d := range mkdirs {
		info, err := pr.lstat(d.path)
		if err != nil {
			return err
		}
		if info == nil {
			pr.pl.ops = append(pr.pl.ops, op{Kind: "mkdir", Path: d.path})
		}
	}
	slices.SortFunc(files, func(a, b *entry) int { return strings.Compare(a.path, b.path) })
	for _, d := range files {
		st, err := envfs.Stat(d.path)
		if err != nil {
			return err
		}
		o := op{Kind: "write", Path: d.path, Content: d.file.Content, Mode: d.file.Mode}
		if d.typ == "link" {
			o = op{Kind: "link", Path: d.path, Link: d.file.Link}
		}
		if st.Type != "absent" {
			if !drifted(st, d.typ, d.file.SHA, d.file.Mode, d.file.Link) {
				continue
			}
			if d.typ == "file" {
				o.Kind = "replace"
			}
			if row, ok := pr.manifest[d.path]; !ok {
				o.Detail = "unmanaged file"
			} else if drifted(st, row.Type, row.SHA, row.Mode, row.Link) {
				if !pr.pl.overwriteDrift {
					pr.refuse("%s %s", d.path, driftRefusal)
					continue
				}
				o.Detail = "drifted: overwritten, backed up"
			}
		}
		pr.pl.ops = append(pr.pl.ops, o)
	}
	return nil
}

func (pr *projector) excludes(roots []*root, current []catalog.Exclude) ([]catalog.Exclude, error) {
	desired := map[string][]string{}
	var out []catalog.Exclude
	for _, r := range roots {
		if r.gitCommon == "" || slices.Contains(desired[r.gitCommon], r.pattern) {
			continue
		}
		desired[r.gitCommon] = append(desired[r.gitCommon], r.pattern)
		out = append(out, catalog.Exclude{GitCommon: r.gitCommon, Pattern: r.pattern})
	}
	mine := map[string][]string{}
	for _, ex := range current {
		mine[ex.GitCommon] = append(mine[ex.GitCommon], ex.Pattern)
	}
	commons := slices.Concat(slices.Collect(maps.Keys(desired)), slices.Collect(maps.Keys(mine)))
	slices.Sort(commons)
	for _, gc := range slices.Compact(commons) {
		all, err := pr.e.Catalog.ExcludePatternsExcept(gc, pr.placement.ID)
		if err != nil {
			return nil, err
		}
		lines := []string{}
		lines = append(lines, all...)
		lines = append(lines, desired[gc]...)
		slices.Sort(lines)
		lines = slices.Compact(lines)
		file := filepath.Join(gc, "info", "exclude")
		have, err := readBlock(file)
		if err != nil {
			return nil, err
		}
		if !slices.Equal(have, lines) {
			pr.pl.ops = append(pr.pl.ops, op{Kind: "exclude", Path: file, Lines: lines, Detail: strings.Join(lines, " ")})
		}
	}
	return out, nil
}

func readBlock(file string) ([]string, error) {
	body, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	lines := []string{}
	in := false
	for _, line := range strings.Split(string(body), "\n") {
		switch {
		case !in && line == envfs.BlockStart:
			in = true
		case in && line == envfs.BlockEnd:
			return lines, nil
		case in:
			lines = append(lines, line)
		}
	}
	if in {
		return nil, fmt.Errorf("%s: unterminated managed block: no %q line", file, envfs.BlockEnd)
	}
	return []string{}, nil
}
