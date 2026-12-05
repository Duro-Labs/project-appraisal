package environment

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"appraisal/internal/envfs"

	"appraisal/internal/catalog"
	"github.com/Duro-Labs/project-appraisal/agent-inventory/scan"
)

const (
	memoryLocation = "claude-memory"
	memoryIndex    = "MEMORY.md"
	maxProjectKey  = 200
)

type memoryFolder struct{ root, dir, index string }

func (e *Env) movedMemory(ws catalog.WorkspaceInfo) string {
	files := []string{filepath.Join(e.Homes.Claude, "settings.json"), filepath.Join(e.Homes.Claude, "settings.local.json")}
	for _, path := range slices.Sorted(slices.Values(ws.Paths)) {
		files = append(files, filepath.Join(path, ".claude", "settings.json"), filepath.Join(path, ".claude", "settings.local.json"))
	}
	for _, file := range files {
		body, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		var settings map[string]json.RawMessage
		if json.Unmarshal(body, &settings) != nil {
			continue
		}
		if _, ok := settings["autoMemoryDirectory"]; ok {
			return file
		}
	}
	return ""
}

func memoryRoot(path string) (string, string) {
	checkout, common, ok := scan.Checkout(filepath.Join(path, ".claude"))
	if !ok {
		return path, ""
	}
	if filepath.Base(common) != ".git" {
		return "", fmt.Sprintf("%s: bare repository, Claude's memory folder is unknown", path)
	}
	if main := filepath.Dir(common); main != checkout {
		if info, err := os.Stat(filepath.Join(checkout, ".git")); err == nil && !info.IsDir() {
			return main, ""
		}
	}
	return checkout, ""
}

func (e *Env) memoryFolders(ws catalog.WorkspaceInfo) ([]memoryFolder, []string, string, error) {
	if ws.Global {
		return nil, nil, "Claude has no global memory folder: add the memory to a project", nil
	}
	if file := e.movedMemory(ws); file != "" {
		return nil, nil, fmt.Sprintf("Claude memory for %s is moved by autoMemoryDirectory in %s; not supported", ws.Name, file), nil
	}
	var warnings []string
	var folders []memoryFolder
	for _, path := range slices.Sorted(slices.Values(ws.Paths)) {
		if info, err := os.Stat(path); err != nil || !info.IsDir() {
			warnings = append(warnings, fmt.Sprintf("workspace path %s is missing; skipped", path))
			continue
		}
		root, why := memoryRoot(path)
		if why != "" {
			return nil, warnings, why, nil
		}
		if slices.ContainsFunc(folders, func(f memoryFolder) bool { return f.root == root }) {
			continue
		}
		key := scan.ClaudeProjectName(root)
		if len(key) > maxProjectKey {
			return nil, warnings, fmt.Sprintf("%s: Claude's project folder name would be longer than %d characters; not supported", root, maxProjectKey), nil
		}
		dir := filepath.Join(e.Homes.Claude, "projects", key, "memory")
		if link, target, ok := e.linkedOnTheWay(dir); ok {
			return nil, warnings, fmt.Sprintf("%s linked to %s: take over or unlink first", link, target), nil
		}
		if info, err := os.Lstat(dir); err == nil && !info.IsDir() {
			return nil, warnings, dir + " is not a folder", nil
		} else if err != nil && !os.IsNotExist(err) {
			return nil, warnings, "", err
		}
		folders = append(folders, memoryFolder{root: root, dir: dir, index: filepath.Join(dir, memoryIndex)})
	}
	return folders, warnings, "", nil
}

const memoryLoadLines, memoryLoadBytes = 200, 25 * 1024

type indexEdit struct {
	path        string
	exists      bool
	mode        uint32
	before, cur []byte
	details     []string
}

type memoryPlanner struct {
	e        *Env
	pl       *plan
	item     catalog.ItemInfo
	ws       catalog.WorkspaceInfo
	p        catalog.Placement
	rows     []catalog.Projection
	lines    []catalog.MemoryLine
	index    map[string]*indexEdit
	order    []string
	fileOps  []op
	refusals []string
}

func (pr *memoryPlanner) refuse(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if !slices.Contains(pr.refusals, msg) {
		pr.refusals = append(pr.refusals, msg)
	}
}

func shaHex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (pr *memoryPlanner) openIndex(path string) *indexEdit {
	if edit := pr.index[path]; edit != nil {
		return edit
	}
	edit := &indexEdit{path: path, mode: 0o644}
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		pr.refuse("%s: %v", path, err)
		return nil
	case info.Mode()&os.ModeSymlink != 0:
		link, _ := os.Readlink(path)
		pr.refuse("%s linked to %s: take over or unlink first", path, link)
		return nil
	case !info.Mode().IsRegular():
		pr.refuse("%s is not a file", path)
		return nil
	default:
		body, err := os.ReadFile(path)
		if err != nil {
			pr.refuse("%s: %v", path, err)
			return nil
		}
		if _, err := envfs.ParseIndex(body); err != nil {
			pr.refuse("%s: %v; fix it by hand", path, err)
			return nil
		}
		edit.exists, edit.mode, edit.before, edit.cur = true, uint32(info.Mode().Perm()), body, bytes.Clone(body)
	}
	pr.index[path] = edit
	pr.order = append(pr.order, path)
	return edit
}

func (pr *memoryPlanner) lineRow(index string) *catalog.MemoryLine {
	for i := range pr.lines {
		if pr.lines[i].Index == index {
			return &pr.lines[i]
		}
	}
	pr.lines = append(pr.lines, catalog.MemoryLine{Index: index, File: pr.item.Name})
	return &pr.lines[len(pr.lines)-1]
}

func frontmatter(body []byte) map[string]string {
	out := map[string]string{}
	text := strings.ReplaceAll(string(body), "\r\n", "\n")
	rest, ok := strings.CutPrefix(text, "---\n")
	if !ok {
		return out
	}
	head, _, ok := strings.Cut(rest, "\n---")
	if !ok {
		return out
	}
	for _, line := range strings.Split(head, "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok || strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
			continue
		}
		out[strings.TrimSpace(key)] = strings.Trim(strings.TrimSpace(value), `"'`)
	}
	return out
}

func memoryLineText(name string, body []byte) string {
	meta := frontmatter(body)
	title := meta["name"]
	if title == "" {
		title = strings.TrimSuffix(name, filepath.Ext(name))
	}
	title = strings.NewReplacer("[", "", "]", "", "\n", " ", "\r", "").Replace(title)
	line := "- [" + title + "](" + name + ")"
	if d := strings.NewReplacer("\n", " ", "\r", "").Replace(meta["description"]); d != "" {
		line += " — " + d
	}
	return line
}

func (pr *memoryPlanner) version() (catalog.File, bool) {
	files, err := pr.e.Catalog.VersionFiles(pr.p.VersionID)
	if err != nil {
		pr.refuse("version %d: %v", pr.p.VersionID, err)
		return catalog.File{}, false
	}
	if len(files) != 1 {
		pr.refuse("%s: a memory version must hold one file, this one holds %d", pr.item.Name, len(files))
		return catalog.File{}, false
	}
	f := files[0]
	switch {
	case f.Absent:
		pr.refuse("content of %s is not stored; choose another version or re-scan the machine that has it", f.Path)
	case len(f.Redacted) > 0:
		pr.refuse("%s is redacted", f.Path)
	case f.Link != "":
		pr.refuse("%s is a link, not a memory file", f.Path)
	case f.Path != pr.item.Name:
		pr.refuse("%s: version file %s does not match the item name", pr.item.Name, f.Path)
	}
	return f, len(pr.refusals) == 0
}

func (pr *memoryPlanner) checkItem() bool {
	name := pr.item.Name
	if name == memoryIndex {
		pr.refuse("%s is Claude's memory index, rebuilt from memory items; it is not placed itself", memoryIndex)
	} else if !validName(name) || filepath.Ext(name) != ".md" {
		pr.refuse("%q cannot be used as a memory file name", name)
	}
	for _, tool := range pr.p.Tools {
		switch tool {
		case "Claude":
		case "Codex":
			pr.refuse("Codex keeps memories in its own database, not a file the catalog can manage")
		case "Cursor":
			pr.refuse("Cursor has no memory files")
		default:
			pr.refuse("unsupported memory tool %s", tool)
		}
	}
	return len(pr.refusals) == 0
}

func (pr *memoryPlanner) activate() error {
	folders, warnings, refused, err := pr.e.memoryFolders(pr.ws)
	if err != nil {
		return err
	}
	pr.pl.warnings = append(pr.pl.warnings, warnings...)
	if refused != "" {
		pr.refuse("%s", refused)
		return nil
	}
	if !pr.checkItem() {
		return nil
	}
	file, ok := pr.version()
	if !ok {
		return nil
	}
	recorded := map[string]catalog.Projection{}
	for _, row := range pr.rows {
		recorded[row.Path] = row
	}
	var rows []catalog.Projection
	for _, folder := range folders {
		target := filepath.Join(folder.dir, pr.item.Name)
		row := catalog.Projection{Path: target, Root: folder.dir, Location: memoryLocation, Type: "file", SHA: file.SHA, Mode: file.Mode}
		st, err := envfs.Stat(target)
		if err != nil {
			return err
		}
		if old, mine := recorded[target]; mine {
			switch {
			case st.Type == "absent" || drifted(st, "file", old.SHA, old.Mode, ""):
				pr.refuse("%s %s", target, driftRefusal)
			case old.SHA != file.SHA || modeClass(old.Mode) != modeClass(file.Mode):
				pr.fileOps = append(pr.fileOps, op{Kind: "memory_file", Path: target, Content: file.Content, Mode: file.Mode, SHA: st.SHA, Detail: "Claude memory (new version)"})
			}
			rows = append(rows, row)
		} else {
			owner, err := pr.e.Catalog.ProjectionAt(target)
			if err == nil && owner.PlacementID != pr.p.ID {
				pr.refuse("%s is already placed by another item", target)
				continue
			} else if err != nil && !errors.Is(err, catalog.ErrNotFound) {
				return err
			}
			switch {
			case st.Type == "absent":
				pr.fileOps = append(pr.fileOps, op{Kind: "memory_file", Path: target, Content: file.Content, Mode: file.Mode, Detail: "Claude memory"})
			case st.Type == "file" && st.SHA == file.SHA:
				pr.fileOps = append(pr.fileOps, op{Kind: "claim_memory", Path: target, SHA: st.SHA, Detail: "Claude memory (claimed in place)"})
			default:
				pr.refuse("%s exists and is not managed: take over memories first, or rename", target)
				continue
			}
			rows = append(rows, row)
		}
		pr.placeLine(folder, file)
	}
	pr.rows = rows
	return nil
}

func lineBefore(body []byte, n int) string {
	if n <= 0 {
		return ""
	}
	lines, err := envfs.ParseIndex(body)
	if err != nil || n > len(lines) {
		return ""
	}
	return lines[n-1].Text
}

func (pr *memoryPlanner) placeLine(folder memoryFolder, file catalog.File) {
	edit := pr.openIndex(folder.index)
	if edit == nil {
		return
	}
	row := pr.lineRow(folder.index)
	if row.Active {
		return
	}
	lines, _ := envfs.ParseIndex(edit.cur)
	linking := envfs.IndexLinksTo(lines, pr.item.Name)
	switch {
	case len(linking) > 1:
		pr.refuse("%s: %d lines link %s; fix it by hand", folder.index, len(linking), pr.item.Name)
		return
	case len(linking) == 1:
		if _, err := pr.e.Catalog.MemoryLineOwner(folder.index, pr.item.Name); err == nil {
			pr.refuse("%s: the line linking %s is owned by another placement", folder.index, pr.item.Name)
			return
		}
		row.Line, row.After, row.Active = linking[0].Text, lineBefore(edit.cur, linking[0].N), true
		pr.pl.ops = append(pr.pl.ops, op{Kind: "claim_line", Path: folder.index, SHA: shaHex(edit.before), Detail: "index line for " + pr.item.Name + " (claimed in place)"})
		return
	}
	text := row.Line
	if text == "" {
		text = memoryLineText(pr.item.Name, file.Content)
	}
	out, at, err := envfs.InsertIndexLine(edit.cur, text, row.After)
	if err != nil {
		pr.refuse("%s: %v", folder.index, err)
		return
	}
	if !edit.exists && len(edit.cur) == 0 {
		row.Created = true
	}
	edit.cur = out
	row.Line, row.After, row.Active = text, lineBefore(out, at), true
	edit.details = append(edit.details, "index line for "+pr.item.Name+" (added)")
	if offset := bytes.Index(out, []byte(text)); at >= memoryLoadLines || offset+len(text) > memoryLoadBytes {
		pr.pl.warnings = append(pr.pl.warnings, fmt.Sprintf("%s: the line for %s is past what Claude loads at session start (first %d lines or %d bytes)", folder.index, pr.item.Name, memoryLoadLines, memoryLoadBytes))
	}
}

func (pr *memoryPlanner) deactivate() error {
	for _, row := range pr.rows {
		if row.Type != "file" {
			continue
		}
		st, err := envfs.Stat(row.Path)
		if err != nil {
			return err
		}
		switch {
		case st.Type == "absent":
			pr.pl.warnings = append(pr.pl.warnings, row.Path+" is already gone")
		case drifted(st, "file", row.SHA, row.Mode, ""):
			pr.refuse("%s %s", row.Path, driftRefusal)
		default:
			pr.fileOps = append(pr.fileOps, op{Kind: "memory_file", Path: row.Path, SHA: st.SHA, Detail: "Claude memory (removed)"})
		}
	}
	pr.rows = []catalog.Projection{}
	for i := range pr.lines {
		row := &pr.lines[i]
		if !row.Active {
			continue
		}
		edit := pr.openIndex(row.Index)
		if edit == nil {
			continue
		}
		if !edit.exists {
			row.Active = false
			continue
		}
		lines, _ := envfs.ParseIndex(edit.cur)
		linking := envfs.IndexLinksTo(lines, row.File)
		out, removed, err := envfs.RemoveIndexLine(edit.cur, row.File, "")
		if errors.Is(err, envfs.ErrIndexLineMissing) {
			row.Active = false
			continue
		}
		if err != nil {
			pr.refuse("%s: %v; fix it by hand", row.Index, err)
			continue
		}
		detail := "index line for " + row.File + " (removed)"
		if removed != row.Line {
			detail = "index line for " + row.File + " (reworded: removing the current text)"
		}
		edit.details = append(edit.details, detail)
		row.After = lineBefore(edit.cur, linking[0].N)
		row.Line, row.Active = removed, false
		edit.cur = out
	}
	return nil
}

func (pr *memoryPlanner) finish() (*plan, error) {
	if len(pr.refusals) > 0 {
		pr.pl.refused = strings.Join(pr.refusals, "; ")
		return pr.pl, nil
	}
	claims := pr.pl.ops
	pr.pl.ops = nil
	for _, o := range pr.fileOps {
		if o.Kind == "memory_file" && o.Content != nil {
			var missing []string
			for d := filepath.Dir(o.Path); d != pr.e.Homes.Claude && d != filepath.Dir(d); d = filepath.Dir(d) {
				if _, err := os.Lstat(d); !errors.Is(err, fs.ErrNotExist) {
					break
				}
				missing = append(missing, d)
			}
			for i := len(missing) - 1; i >= 0; i-- {
				if !slices.ContainsFunc(pr.pl.ops, func(x op) bool { return x.Path == missing[i] }) {
					pr.pl.ops = append(pr.pl.ops, op{Kind: "mkdir", Path: missing[i], Detail: "Claude memory folder"})
				}
			}
		}
	}
	pr.pl.ops = append(pr.pl.ops, pr.fileOps...)
	pr.pl.ops = append(pr.pl.ops, claims...)
	for _, path := range pr.order {
		edit := pr.index[path]
		if bytes.Equal(edit.before, edit.cur) && edit.exists {
			continue
		}
		if !edit.exists && len(edit.cur) == 0 {
			continue
		}
		sha := ""
		if edit.exists {
			sha = shaHex(edit.before)
		}
		content := edit.cur
		created := slices.ContainsFunc(pr.lines, func(l catalog.MemoryLine) bool { return l.Index == path && l.Created })
		if len(content) == 0 && created {
			content = nil
		}
		pr.pl.ops = append(pr.pl.ops, op{Kind: "memory_index", Path: path, Content: content, Mode: edit.mode, SHA: sha, Detail: strings.Join(edit.details, "; ")})
	}
	lines := pr.lines
	if lines == nil {
		lines = []catalog.MemoryLine{}
	}
	change := catalog.PlacementChange{Placement: pr.p, Projections: pr.rows, MemoryLines: lines}
	pr.pl.placement = &change
	pr.pl.commit = func() error {
		_, err := pr.e.Catalog.SavePlacement(change)
		return err
	}
	return pr.pl, nil
}

func (e *Env) projectMemory(action string, item catalog.ItemInfo, ws catalog.WorkspaceInfo, p catalog.Placement, activate bool) (*plan, error) {
	pr := &memoryPlanner{e: e, item: item, ws: ws, p: p, index: map[string]*indexEdit{},
		pl: &plan{action: action, keys: []catalog.PlacementKey{{ItemID: item.ID, WorkspaceID: ws.ID}}}}
	if p.ID != 0 {
		var err error
		if pr.rows, err = e.Catalog.Projections(p.ID); err != nil {
			return nil, err
		}
		if pr.lines, err = e.Catalog.MemoryLines(p.ID); err != nil {
			return nil, err
		}
	}
	var err error
	if activate {
		err = pr.activate()
	} else {
		err = pr.deactivate()
	}
	if err != nil {
		return nil, err
	}
	return pr.finish()
}
