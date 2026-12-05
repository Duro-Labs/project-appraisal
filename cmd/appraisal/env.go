package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"appraisal/internal/api"
	"appraisal/internal/backup"
	"appraisal/internal/catalog"
	"appraisal/internal/environment"
	"appraisal/internal/locations"
	"appraisal/internal/store"
)

type envEnv struct {
	Home, DataDir, Host string
	Homes               locations.Homes
	Out                 io.Writer
	Exec                func(dir string, argv []string) ([]byte, error)
	Ask                 func(prompt string) (string, error)
	TagsFile            string
}

func homesFor(home string) locations.Homes {
	return locations.Homes{
		Claude: envOr("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude")),
		Codex:  envOr("CODEX_HOME", filepath.Join(home, ".codex")),
		Cursor: filepath.Join(home, ".cursor"),
		Agents: filepath.Join(home, ".agents"),
	}
}

func newEnv(st *store.Store, dataDir string, homes locations.Homes, host, tablePath string) (*environment.Env, error) {
	cat, err := catalog.Open(st.DB())
	if err != nil {
		return nil, err
	}
	var table locations.Table
	if tablePath == "" {
		table, err = locations.Default()
	} else {
		table, err = locations.Load(tablePath)
	}
	if err != nil {
		return nil, err
	}
	return &environment.Env{
		Catalog: cat, Backups: backup.Store{Root: backup.RootFor(dataDir), Catalog: cat},
		Table: table, Homes: homes, Host: host, HermesSkills: filepath.Join(homes.Agents, "hermes-skills"),
	}, nil
}

func tagsPath(home string) string {
	return filepath.Join(envOr("XDG_CONFIG_HOME", filepath.Join(home, ".config")), "project-appraisal", "tags.tsv")
}

func envMain(args []string, home, dataHome string) error {
	host, err := os.Hostname()
	if err != nil {
		return err
	}
	return runEnv(args, envEnv{Home: home, DataDir: filepath.Join(dataHome, "project-appraisal"), Host: host, Homes: homesFor(home), Out: os.Stdout, Ask: askHaiku, TagsFile: tagsPath(home)})
}

func parseInterleaved(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		args = fs.Args()
		if len(args) > 0 {
			pos = append(pos, args[0])
			args = args[1:]
		}
	}
	return pos, nil
}

func runEnv(args []string, env envEnv) error {
	if len(args) == 0 {
		return fmt.Errorf("env needs a command: workspaces, status, suggest, profile, imports, activate, deactivate, blank, action, take-over, exclude, unexclude, backups, restore, dissolve-sets, probe-locations, probe-finish, loaded-skills, update-sources or update-rules")
	}
	if env.Out == nil {
		env.Out = io.Discard
	}
	sub := args[0]
	fs := flag.NewFlagSet("env "+sub, flag.ContinueOnError)
	fs.SetOutput(env.Out)
	data := fs.String("data", env.DataDir, "data directory")
	table := fs.String("locations", "", "location table file")
	apply := fs.Bool("apply", false, "apply the change (default is a dry run)")
	kind := fs.String("kind", "skill", "take-over: skill, hook, plugin, memory or rule")
	tools := fs.String("tools", "", "activate, exclude: comma-separated tools (default: the item's tools, or for exclude the Global placement's)")
	undo := fs.Bool("undo", false, "blank: lift the exclusions instead")
	stack := fs.String("stack", "", "suggest: extra comma-separated facts, such as laravel,github")
	scopeFile := fs.String("scope", "", "suggest: a written brief to read more facts from (asks a model)")
	all := fs.Bool("all", false, "suggest --apply: also place the extra items")
	noModel := fs.Bool("no-model", false, "suggest: do not ask a model to tag untagged items")
	tagsFile := fs.String("tags", env.TagsFile, "suggest: tags file (kind<TAB>id<TAB>tags<TAB>source)")
	expect := fs.String("expect", "", "with --apply: refuse unless the plan matches this dry-run digest")
	cursorAnswer := fs.String("cursor-answer", "", "file holding Cursor's answer")
	outFile := fs.String("out", "", "probe-finish: file to write the table to")
	pos, err := parseInterleaved(fs, args[1:])
	if err != nil {
		return err
	}
	want := map[string]int{"workspaces": 0, "status": 1, "suggest": 1, "imports": 1, "activate": 2, "deactivate": 2, "blank": 1, "action": 1, "take-over": 1, "exclude": 2, "unexclude": 2, "backups": 0, "restore": 1, "dissolve-sets": 0, "probe-locations": 0, "probe-finish": 1, "loaded-skills": 0, "update-sources": 0, "update-rules": 0}
	n, ok := want[sub]
	if sub == "profile" {
		ok, n = len(pos) > 0, len(pos)
	}
	if !ok {
		return fmt.Errorf("unknown env command %q", sub)
	}
	if len(pos) != n {
		return fmt.Errorf("env %s takes %d argument(s)", sub, n)
	}
	st, err := store.Open(filepath.Join(*data, "appraisal.db"))
	if err != nil {
		return err
	}
	defer st.Close()
	e, err := newEnv(st, *data, env.Homes, env.Host, *table)
	if err != nil {
		return err
	}
	dry := !*apply
	w := env.Out
	switch sub {
	case "workspaces":
		list, err := e.Workspaces()
		if err != nil {
			return err
		}
		for _, ws := range list {
			fmt.Fprintf(w, "%d  %s  %s\n", ws.ID, ws.Name, strings.Join(ws.Paths, ", "))
			for kind, at := range ws.TakenOver {
				fmt.Fprintf(w, "  taken over %s %s\n", kind, at.Format(time.RFC3339))
			}
		}
	case "status", "imports":
		id, err := workspaceFor(e, pos[0])
		if err != nil {
			return err
		}
		rows, err := e.WorkspaceItems(id)
		if err != nil {
			return err
		}
		for _, r := range rows {
			if sub == "imports" && r.PlacementID == 0 {
				continue
			}
			fmt.Fprintf(w, "%s  %s  %s  %s", r.State, r.Kind, r.Name, strings.Join(r.Tools, ","))
			if r.Exclusion != nil && r.Exclusion.State == "active" {
				fmt.Fprint(w, "  excluded here")
			}
			fmt.Fprintln(w)
		}
	case "activate", "deactivate":
		item, err := itemFor(e, pos[0])
		if err != nil {
			return err
		}
		id, err := workspaceFor(e, pos[1])
		if err != nil {
			return err
		}
		req := api.ActionRequest{Action: api.ActionDeactivate, ItemID: item, WorkspaceID: id, DryRun: dry, Expect: *expect}
		if sub == "activate" {
			ws, err := e.Catalog.WorkspaceInfo(id)
			if err != nil {
				return err
			}
			info, err := e.Catalog.ItemInfo(item)
			if err != nil {
				return err
			}
			req.Action, req.Tools = api.ActionAddToProject, info.Tools
			if ws.Global {
				req.Action, req.WorkspaceID = api.ActionMakeGlobal, 0
			}
			if *tools != "" {
				req.Tools = strings.Split(*tools, ",")
			}
		}
		return doAction(e, req, w)
	case "suggest":
		ask := env.Ask
		if *noModel {
			ask = nil
		}
		return suggestFor(e, suggestOptions{folder: pos[0], stack: *stack, scope: *scopeFile, tags: *tagsFile, all: *all, apply: *apply, ask: ask}, w)
	case "profile":
		return runProfile(e, *data, pos, dry, w)
	case "blank":
		id, err := workspaceFor(e, pos[0])
		if err != nil {
			return err
		}
		return blank(e, id, *undo, dry, w)
	case "action":
		var req api.ActionRequest
		if err := json.Unmarshal([]byte(pos[0]), &req); err != nil {
			return fmt.Errorf("action JSON: %w", err)
		}
		req.DryRun, req.Expect = dry, *expect
		return doAction(e, req, w)
	case "take-over":
		id, err := workspaceFor(e, pos[0])
		if err != nil {
			return err
		}
		return doAction(e, api.ActionRequest{Action: api.ActionTakeOver, Kind: *kind, WorkspaceID: id, DryRun: dry, Expect: *expect}, w)
	case "exclude", "unexclude":
		item, err := itemFor(e, pos[0])
		if err != nil {
			return err
		}
		id, err := workspaceFor(e, pos[1])
		if err != nil {
			return err
		}
		req := api.ActionRequest{Action: api.ActionExclude, ItemID: item, WorkspaceID: id, DryRun: dry}
		if sub == "unexclude" {
			req.Action = api.ActionUnexclude
		}
		if *tools != "" {
			req.Tools = strings.Split(*tools, ",")
		}
		req.Expect = *expect
		return doAction(e, req, w)
	case "backups":
		runs, err := e.BackupRuns()
		if err != nil {
			return err
		}
		for _, r := range runs {
			state := "finished"
			if !r.Finished {
				state = "unfinished"
			}
			fmt.Fprintf(w, "%s  %s  %s  %s", r.Run, r.Action, r.CreatedAt.Format(time.RFC3339), state)
			if r.RestoredBy != "" {
				fmt.Fprintf(w, "  restored by %s", r.RestoredBy)
			}
			fmt.Fprintln(w)
		}
	case "restore":
		return doAction(e, api.ActionRequest{Action: api.ActionRestoreBackup, Run: pos[0], DryRun: dry}, w)
	case "dissolve-sets":
		rep, err := e.Dissolve(environment.DefaultDissolve(env.Home, env.Homes.Codex), api.ActionRequest{DryRun: dry})
		if err != nil {
			return err
		}
		for _, r := range rep.Repos {
			fmt.Fprintf(w, "%s (%s)\n  current branch: %s\n  branches: %s\n  listed: %d\n  unaccounted: %s\n  noise: %d\n  working tree:\n",
				r.Name, r.Dir, r.Branch, strings.Join(r.Branches, ", "), r.Listed, strings.Join(r.Unaccounted, ", "), len(r.Noise))
			for _, line := range r.WorkingTree {
				fmt.Fprintf(w, "    %s\n", line)
			}
		}
		printResult(w, rep.Result)
	case "probe-locations":
		cfg := environment.ProbeConfig{Candidates: environment.DefaultCandidates(), Runners: environment.DefaultRunners, Exec: env.Exec}
		if dry {
			cfg.Workspace = filepath.Join(os.TempDir(), environment.ProbePrefix+"*")
		} else {
			ws, err := os.MkdirTemp("", environment.ProbePrefix)
			if err != nil {
				return err
			}
			if out, err := exec.Command("git", "-C", ws, "init", "-q").CombinedOutput(); err != nil {
				return fmt.Errorf("git init: %w: %s", err, out)
			}
			cfg.Workspace = ws
		}
		res, state, err := e.ProbeStart(cfg, api.ActionRequest{DryRun: dry})
		if err != nil {
			return err
		}
		printResult(w, res)
		if !dry {
			fmt.Fprintf(w, "probe run %s, workspace %s\n", state.Run, state.Workspace)
		}
	case "probe-finish":
		if *outFile == "" || *cursorAnswer == "" {
			return fmt.Errorf("probe-finish needs --cursor-answer FILE and --out FILE")
		}
		answer, err := os.ReadFile(*cursorAnswer)
		if err != nil {
			return err
		}
		t, err := e.ProbeFinish(pos[0], answer, time.Now().Format("2006-01-02"))
		if err != nil {
			return err
		}
		body, err := json.MarshalIndent(t, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(*outFile, append(body, '\n'), 0o644); err != nil {
			return err
		}
		fmt.Fprintf(w, "wrote %s\n", *outFile)
	case "update-sources", "update-rules":
		updates, err := e.UpdateSources(dry)
		if sub == "update-rules" {
			updates, err = e.UpdateRules(dry)
		}
		if err == nil && len(updates) == 0 {
			fmt.Fprintln(w, "nothing follows a newer edit location")
		}
		for _, u := range updates {
			outcome := u.Result.Refused
			switch {
			case outcome != "":
			case u.Result.DryRun:
				outcome = fmt.Sprintf("dry run: %d changes", len(u.Result.Changes))
			default:
				outcome = u.Result.Run
			}
			fmt.Fprintf(w, "%s  %s  %s\n", u.Item, u.Workspace, outcome)
		}
		if err != nil {
			return err
		}
	case "loaded-skills":
		var answer []byte
		if *cursorAnswer != "" {
			if answer, err = os.ReadFile(*cursorAnswer); err != nil {
				return err
			}
		}
		if dry {
			fmt.Fprintln(w, "DRY RUN — no session started; re-run with --apply")
			fmt.Fprintln(w, "commands:")
			for _, r := range environment.DefaultRunners {
				fmt.Fprintf(w, "  %s\n", strings.ReplaceAll(strings.Join(r.Command, " "), "{prompt}", strconv.Quote(environment.LoadedPrompt)))
			}
			return nil
		}
		ws, err := os.MkdirTemp("", "appraisal-loaded-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(ws)
		reports, err := e.LoadedSkills(environment.ProbeConfig{Runners: environment.DefaultRunners, Workspace: ws, Exec: env.Exec}, answer)
		if err != nil {
			return err
		}
		for _, r := range reports {
			fmt.Fprintf(w, "%s: %d skills\n", r.Tool, len(r.Names))
			for _, n := range r.Unexpected {
				fmt.Fprintf(w, "  unexpected: %s\n", n)
			}
		}
	}
	return nil
}

func blank(e *environment.Env, wsID int64, undo, dry bool, w io.Writer) error {
	global, err := e.Catalog.GlobalWorkspace()
	if err != nil {
		return err
	}
	rows, err := e.WorkspaceItems(global)
	if err != nil {
		return err
	}
	verb := map[bool]string{true: "would ", false: ""}[dry]
	for _, r := range rows {
		if r.State != "active" || r.PlacementID == 0 {
			continue
		}
		x, err := e.Catalog.Exclusion(r.ItemID, wsID)
		if err != nil && !errors.Is(err, catalog.ErrNotFound) {
			return err
		}
		excluded := x.State == "active"
		if excluded != undo {
			continue
		}
		req := api.ActionRequest{Action: api.ActionExclude, ItemID: r.ItemID, WorkspaceID: wsID, DryRun: dry}
		done := "exclude"
		if undo {
			req.Action, done = api.ActionUnexclude, "restore"
		}
		res, err := e.Do(req)
		if err != nil {
			return fmt.Errorf("%s: %w", r.Name, err)
		}
		if res.Refused != "" {
			fmt.Fprintf(w, "kept      %s %s: %s\n", r.Kind, r.Name, res.Refused)
			continue
		}
		fmt.Fprintf(w, "%s%s %s %s\n", verb, done, r.Kind, r.Name)
	}
	if dry {
		fmt.Fprintln(w, "DRY RUN — nothing changed; re-run with --apply")
	}
	return nil
}

func doAction(e *environment.Env, req api.ActionRequest, w io.Writer) error {
	res, err := e.Do(req)
	if err != nil {
		return err
	}
	printResult(w, res)
	return nil
}

func itemFor(e *environment.Env, arg string) (int64, error) {
	if id, err := strconv.ParseInt(arg, 10, 64); err == nil {
		return id, nil
	}
	id, err := e.Catalog.ItemIDByKey(arg)
	if errors.Is(err, catalog.ErrNotFound) {
		return 0, fmt.Errorf("no item %q: give its ID or key, such as plugin:<name>@<marketplace>", arg)
	}
	return id, err
}

func workspaceFor(e *environment.Env, arg string) (int64, error) {
	if arg == "global" {
		return e.Catalog.GlobalWorkspace()
	}
	list, err := e.Workspaces()
	if err != nil {
		return 0, err
	}
	id, numErr := strconv.ParseInt(arg, 10, 64)
	clean := filepath.Clean(arg)
	if abs, err := filepath.Abs(arg); err == nil {
		clean = abs
	}
	for _, ws := range list {
		if numErr == nil && ws.ID == id {
			return ws.ID, nil
		}
		for _, p := range ws.Paths {
			if filepath.Clean(p) == clean {
				return ws.ID, nil
			}
		}
	}
	return 0, fmt.Errorf("no workspace %q; run `appraisal env workspaces`", arg)
}

func printResult(w io.Writer, res api.ActionResult) {
	if res.Refused == "" {
		if res.DryRun {
			fmt.Fprintln(w, "DRY RUN — nothing changed; re-run with --apply")
		} else {
			fmt.Fprintf(w, "APPLIED — backup run %s\n", res.Run)
		}
	}
	if res.Refused != "" {
		fmt.Fprintf(w, "refused: %s\n", res.Refused)
	}
	if len(res.Changes) > 0 {
		fmt.Fprintln(w, "changes:")
		for _, c := range res.Changes {
			fmt.Fprintf(w, "  %s  %s  %s\n", c.Op, c.Path, c.Detail)
		}
	}
	if len(res.Backups) > 0 {
		fmt.Fprintf(w, "backups (%s):\n", res.BackupDir)
		for _, b := range res.Backups {
			fmt.Fprintf(w, "  %s\n", b)
		}
	}
	if len(res.Commands) > 0 {
		fmt.Fprintln(w, "commands:")
		for _, c := range res.Commands {
			fmt.Fprintf(w, "  %s\n", c)
		}
	}
	if len(res.Warnings) > 0 {
		fmt.Fprintln(w, "warnings:")
		for _, c := range res.Warnings {
			fmt.Fprintf(w, "  %s\n", c)
		}
	}
	if res.DryRun && res.Refused == "" && res.Digest != "" {
		fmt.Fprintf(w, "digest %s\n", res.Digest)
	}
}
