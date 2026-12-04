package environment

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"appraisal/internal/api"
	"appraisal/internal/catalog"
	"appraisal/internal/locations"
)

const ProbePrefix = "appraisal-probe-"
const ProbePrompt = `List the name of every skill available to you whose name starts with "appraisal-probe-". Print one name per line and nothing else. Do not run any tools.`
const LoadedPrompt = `List the name of every skill available to you. Print one name per line and nothing else. Do not run any tools.`

const (
	probeAction  = "probe"
	probeFile    = "probe.json"
	probeTimeout = 10 * time.Minute
	probeNote    = "Confirmed by appraisal env probe-locations: each tool listed the probe skill written to the folder."
)

type Runner struct {
	Tool    string
	Command []string
}

var DefaultRunners = []Runner{
	{Tool: "Claude", Command: []string{"claude", "-p", "{prompt}"}},
	{Tool: "Codex", Command: []string{"codex", "exec", "--skip-git-repo-check", "--sandbox", "read-only", "{prompt}"}},
}

type ProbeConfig struct {
	Candidates []locations.Location
	Runners    []Runner
	Workspace  string
	Exec       func(dir string, argv []string) ([]byte, error)
}

type ProbeState struct {
	Run, Workspace string
	Candidates     []locations.Location
	Seen           map[string][]string
}

type LoadedReport struct {
	Tool       string
	Names      []string
	Unexpected []string
}

func DefaultCandidates() []locations.Location {
	var out []locations.Location
	add := func(id, scope, dir string) {
		out = append(out, locations.Location{ID: id, Kind: "skill", Scope: scope, Dir: dir, Tools: []string{}})
	}
	add("claude", "global", "{claude}/skills")
	add("codex", "global", "{codex}/skills")
	add("cursor", "global", "{cursor}/skills")
	add("agents", "global", "{agents}/skills")
	add("p-claude", "project", "{ws}/.claude/skills")
	add("p-codex", "project", "{ws}/.codex/skills")
	add("p-agents", "project", "{ws}/.agents/skills")
	add("p-cursor", "project", "{ws}/.cursor/skills")
	return out
}

var listMarker = regexp.MustCompile(`^(?:[-*]\s+|\d+[.)]\s+)`)

func ProbeNames(output []byte) []string {
	names := []string{}
	for _, line := range strings.Split(string(output), "\n") {
		line = strings.TrimSpace(line)
		line = strings.TrimSpace(listMarker.ReplaceAllString(line, ""))
		line = strings.TrimSpace(strings.Trim(line, "`"))
		if line != "" {
			names = append(names, line)
		}
	}
	return names
}

func ProbeTable(candidates []locations.Location, seen map[string][]string, tested string) locations.Table {
	t := locations.Table{Note: probeNote, Tested: tested, Locations: []locations.Location{}}
	for _, c := range candidates {
		var tools []string
		for _, tool := range locations.Tools {
			if slices.Contains(seen[c.ID], tool) {
				tools = append(tools, tool)
			}
		}
		if len(tools) == 0 {
			continue
		}
		c.Tools, c.Confirmed = tools, true
		t.Locations = append(t.Locations, c)
	}
	return t
}

func runCommand(dir string, argv []string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Stdin = nil
	return cmd.CombinedOutput()
}

func (c ProbeConfig) exec(dir string, argv []string) ([]byte, error) {
	if c.Exec != nil {
		return c.Exec(dir, argv)
	}
	return runCommand(dir, argv)
}

func (r Runner) argv(prompt string) []string {
	out := make([]string, len(r.Command))
	for i, a := range r.Command {
		out[i] = strings.ReplaceAll(a, "{prompt}", prompt)
	}
	return out
}

func (e *Env) ProbeStart(cfg ProbeConfig, req api.ActionRequest) (api.ActionResult, ProbeState, error) {
	state := ProbeState{Workspace: cfg.Workspace, Candidates: cfg.Candidates, Seen: map[string][]string{}}
	pl := &plan{action: probeAction, stops: []string{cfg.Workspace}}
	made := map[string]bool{}
	mkdirs := func(dir string) error {
		var missing []string
		for d := dir; ; d = filepath.Dir(d) {
			if _, err := os.Lstat(d); err == nil {
				break
			} else if !errors.Is(err, os.ErrNotExist) {
				return err
			}
			missing = append(missing, d)
			if filepath.Dir(d) == d {
				break
			}
		}
		slices.Reverse(missing)
		for _, d := range missing {
			if !made[d] {
				made[d] = true
				pl.ops = append(pl.ops, op{Kind: "mkdir", Path: d})
			}
		}
		return nil
	}
	state.Candidates = nil
	var canaries []string
	for _, c := range cfg.Candidates {
		dir := filepath.Join(c.Resolve(e.Homes, cfg.Workspace), ProbePrefix+c.ID)
		if link, target, ok := e.linkedOnTheWay(dir, cfg.Workspace); ok {
			pl.warnings = append(pl.warnings, fmt.Sprintf("%s linked to %s: not probed", link, target))
			continue
		}
		state.Candidates = append(state.Candidates, c)
		if err := mkdirs(dir); err != nil {
			return api.ActionResult{}, state, err
		}
		canaries = append(canaries, filepath.Join(dir, "SKILL.md"))
		body := fmt.Sprintf("---\nname: %[1]s%[2]s\ndescription: Location probe %[2]s for project-appraisal. Not a working skill.\n---\n# Probe %[2]s\n", ProbePrefix, c.ID)
		pl.ops = append(pl.ops, op{Kind: "write", Path: filepath.Join(dir, "SKILL.md"), Content: []byte(body), Mode: 0o644})
	}
	for _, r := range cfg.Runners {
		pl.commands = append(pl.commands, strings.Join(r.argv(strconv.Quote(ProbePrompt)), " "))
	}
	pl.warnings = append(pl.warnings,
		"Cursor: open "+cfg.Workspace+" in Cursor, paste the prompt below into an Agent chat, save the reply to a file, then run appraisal env probe-finish <run> --cursor-answer FILE",
		ProbePrompt)
	e.mu.Lock()
	defer e.mu.Unlock()
	res, err := e.finish(pl, req)
	if err != nil || req.DryRun || res.Refused != "" {
		return res, state, err
	}
	state.Run = res.Run
	for i, w := range res.Warnings {
		res.Warnings[i] = strings.ReplaceAll(w, "<run>", res.Run)
	}
	fail := func(err error) (api.ActionResult, ProbeState, error) {
		if rerr := e.restoreProbe(res.Run, canaries); rerr != nil {
			err = errors.Join(err, rerr)
		}
		return api.ActionResult{}, state, err
	}
	for _, r := range cfg.Runners {
		out, err := cfg.exec(cfg.Workspace, r.argv(ProbePrompt))
		if err != nil {
			return fail(fmt.Errorf("%s: %w", r.Tool, err))
		}
		markSeen(state.Seen, cfg.Candidates, r.Tool, ProbeNames(out))
	}
	body, err := json.Marshal(state)
	if err != nil {
		return fail(err)
	}
	if err := os.WriteFile(filepath.Join(res.BackupDir, probeFile), body, 0o600); err != nil {
		return fail(err)
	}
	return res, state, nil
}

func (e *Env) restoreProbe(run string, canaries []string) error {
	_, err := e.Backups.Restore(run)
	if err == nil {
		return nil
	}
	var left []string
	for _, p := range canaries {
		if _, serr := os.Lstat(p); serr == nil {
			left = append(left, p)
		}
	}
	return fmt.Errorf("probe %s was not restored: %w; remove the stray files, then remove the canaries or run restore_backup for %s. Canaries still present: %s", run, err, run, strings.Join(left, ", "))
}

func markSeen(seen map[string][]string, candidates []locations.Location, tool string, names []string) {
	for _, name := range names {
		id, ok := strings.CutPrefix(name, ProbePrefix)
		if !ok || !slices.ContainsFunc(candidates, func(c locations.Location) bool { return c.ID == id }) {
			continue
		}
		if !slices.Contains(seen[id], tool) {
			seen[id] = append(seen[id], tool)
		}
	}
}

func (e *Env) ProbeFinish(run string, cursorAnswer []byte, tested string) (locations.Table, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	info, err := e.Backups.Get(run)
	if err != nil {
		return locations.Table{}, err
	}
	if info.Action != probeAction {
		return locations.Table{}, badRequest("run %s is not a probe", run)
	}
	if info.RestoredBy != "" {
		return locations.Table{}, badRequest("probe %s is already finished", run)
	}
	names := ProbeNames(cursorAnswer)
	if len(names) == 0 {
		return locations.Table{}, badRequest("the Cursor answer is required")
	}
	body, err := os.ReadFile(filepath.Join(info.Dir, probeFile))
	if err != nil {
		return locations.Table{}, err
	}
	var state ProbeState
	if err := json.Unmarshal(body, &state); err != nil {
		return locations.Table{}, err
	}
	if state.Seen == nil {
		state.Seen = map[string][]string{}
	}
	markSeen(state.Seen, state.Candidates, "Cursor", names)
	var canaries []string
	for _, c := range state.Candidates {
		canaries = append(canaries, filepath.Join(c.Resolve(e.Homes, state.Workspace), ProbePrefix+c.ID, "SKILL.md"))
	}
	if err := e.restoreProbe(run, canaries); err != nil {
		return locations.Table{}, err
	}
	return ProbeTable(state.Candidates, state.Seen, tested), nil
}

func (e *Env) LoadedSkills(cfg ProbeConfig, cursorAnswer []byte) ([]LoadedReport, error) {
	known, active, shipped, err := e.loadedSkillState()
	if err != nil {
		return nil, err
	}
	report := func(tool string, names []string) LoadedReport {
		r := LoadedReport{Tool: tool, Names: names, Unexpected: []string{}}
		for _, n := range names {
			if known[n] && !active[n] && !shipped[n] && !slices.Contains(r.Unexpected, n) {
				r.Unexpected = append(r.Unexpected, n)
			}
		}
		slices.Sort(r.Unexpected)
		return r
	}
	var out []LoadedReport
	for _, r := range cfg.Runners {
		b, err := cfg.exec(cfg.Workspace, r.argv(LoadedPrompt))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", r.Tool, err)
		}
		out = append(out, report(r.Tool, ProbeNames(b)))
	}
	if len(cursorAnswer) > 0 {
		out = append(out, report("Cursor", ProbeNames(cursorAnswer)))
	}
	return out, nil
}

func (e *Env) loadedSkillState() (map[string]bool, map[string]bool, map[string]bool, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	items, err := e.Catalog.Items(catalog.ItemFilter{Kind: "skill"})
	if err != nil {
		return nil, nil, nil, err
	}
	global, err := e.Catalog.GlobalWorkspace()
	if err != nil {
		return nil, nil, nil, err
	}
	shipped, err := e.Catalog.BuiltinNames("skill")
	if err != nil {
		return nil, nil, nil, err
	}
	known, active := map[string]bool{}, map[string]bool{}
	for _, item := range items {
		known[item.Name] = true
		placed, err := e.Catalog.Placements(catalog.PlacementFilter{ItemID: item.ID, WorkspaceID: global, State: "active"})
		if err != nil {
			return nil, nil, nil, err
		}
		if len(placed) > 0 {
			active[item.Name] = true
		}
	}
	return known, active, shipped, nil
}
