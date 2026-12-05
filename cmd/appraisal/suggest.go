package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"appraisal/internal/api"
	"appraisal/internal/catalog"
	"appraisal/internal/environment"
	"appraisal/internal/suggest"
)

const (
	tagModel   = "claude-haiku-5-5"
	askTimeout = 3 * time.Minute
)

type suggestOptions struct {
	folder, stack, scope, tags string
	all, apply                 bool
	ask                        func(string) (string, error)
}

func askHaiku(prompt string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), askTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "claude", "-p", "--model", tagModel)
	cmd.Stdin = strings.NewReader(prompt)
	out, err := cmd.Output()
	return string(out), err
}

func suggestFor(e *environment.Env, o suggestOptions, w io.Writer) error {
	folder, err := filepath.Abs(o.folder)
	if err != nil {
		return err
	}
	facts := suggest.Facts(folder)
	if o.stack != "" {
		facts = append(facts, strings.Split(o.stack, ",")...)
	}
	if o.scope != "" {
		brief, err := os.ReadFile(o.scope)
		if err != nil {
			return err
		}
		if o.ask == nil {
			return fmt.Errorf("--scope needs a model; drop --no-model or use --stack")
		}
		answer, err := o.ask(suggest.ScopePrompt(string(brief)))
		if err != nil {
			return fmt.Errorf("reading the scope with the model: %w", err)
		}
		from := suggest.ParseScopeAnswer(answer)
		fmt.Fprintf(w, "From %s: %s\n", o.scope, strings.Join(from, " "))
		facts = append(facts, from...)
	}
	facts = suggest.Normalize(facts)
	wsID, wsErr := workspaceFor(e, folder)
	items, err := suggestItems(e, wsID)
	if err != nil {
		return err
	}
	tags, err := suggest.ReadTags(o.tags)
	if err != nil {
		return err
	}
	if untagged := suggest.Untagged(items, tags); len(untagged) > 0 && o.ask != nil {
		fmt.Fprintf(w, "tagging %d new item(s) with %s...\n", len(untagged), tagModel)
		answer, err := o.ask(suggest.TagPrompt(untagged))
		if err != nil {
			fmt.Fprintf(w, "  the model failed (%v); those items stay untagged\n", err)
		} else if lines := suggest.ParseTagAnswer(answer, untagged); len(lines) > 0 {
			if err := os.MkdirAll(filepath.Dir(o.tags), 0o755); err != nil {
				return err
			}
			if err := suggest.AppendTags(o.tags, lines); err != nil {
				return err
			}
			if tags, err = suggest.ReadTags(o.tags); err != nil {
				return err
			}
		}
	}
	fmt.Fprintf(w, "Project: %s\nDetected: %s\n", folder, strings.Join(facts, " "))
	if !slices.Contains(facts, "git") {
		fmt.Fprintln(w, "Not a git repo yet: items that need git or GitHub are held back. Add --stack git,github for a project that will have them.")
	}
	picks := suggest.Match(items, tags, facts)
	if len(picks) == 0 {
		fmt.Fprintf(w, "Nothing in the catalog matches. Add facts with --stack, or tag items in %s.\n", o.tags)
		return nil
	}
	group := ""
	for _, p := range picks {
		g := p.Group
		if p.Extra {
			g = "~" + g
		}
		if g != group {
			group = g
			switch {
			case p.Extra:
				fmt.Fprintf(w, "\nALSO AVAILABLE (%s; --all places them)\n", strings.Replace(p.Group, "core", "any project", 1))
			case p.Group == "core":
				fmt.Fprintln(w, "\nCORE (any project)")
			default:
				fmt.Fprintf(w, "\nSTACK: %s\n", p.Group)
			}
		}
		mark := ""
		if p.Placed {
			mark = "[placed] "
		}
		desc := p.Description
		if len(desc) > 100 {
			desc = desc[:100]
		}
		fmt.Fprintf(w, "  %-6s %s\n         %s%s\n", p.Kind, p.ID, mark, desc)
	}
	fmt.Fprintln(w)
	var todo []suggest.Pick
	for _, p := range picks {
		if !p.Placed && (!p.Extra || o.all) {
			todo = append(todo, p)
		}
	}
	switch {
	case len(todo) == 0:
		fmt.Fprintln(w, "Everything suggested is already placed.")
	case wsErr != nil:
		fmt.Fprintf(w, "%s is not a catalog workspace yet: run `appraisal catalog scan --workspace %s`, then suggest again to place these.\n", folder, folder)
	case !o.apply:
		fmt.Fprintf(w, "To place the %d suggested item(s): appraisal env suggest %s --apply%s\n", len(todo), folder, map[bool]string{true: " --all"}[o.all])
	default:
		for _, p := range todo {
			id, err := e.Catalog.ItemIDByKey(p.Key)
			if err != nil {
				return err
			}
			info, err := e.Catalog.ItemInfo(id)
			if err != nil {
				return err
			}
			res, err := e.Do(api.ActionRequest{Action: api.ActionAddToProject, ItemID: id, WorkspaceID: wsID, Tools: info.Tools})
			if err != nil {
				return fmt.Errorf("%s: %w", p.Key, err)
			}
			if res.Refused != "" {
				fmt.Fprintf(w, "kept   %s %s: %s\n", p.Kind, p.ID, res.Refused)
				continue
			}
			fmt.Fprintf(w, "placed %s %s\n", p.Kind, p.ID)
		}
	}
	return nil
}

func suggestItems(e *environment.Env, wsID int64) ([]suggest.Item, error) {
	placed := map[int64]bool{}
	global, err := e.Catalog.GlobalWorkspace()
	if err != nil {
		return nil, err
	}
	rows, err := e.WorkspaceItems(global)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if r.State != "active" || r.PlacementID == 0 {
			continue
		}
		if wsID != 0 {
			x, err := e.Catalog.Exclusion(r.ItemID, wsID)
			if err != nil && !errors.Is(err, catalog.ErrNotFound) {
				return nil, err
			}
			if x.State == "active" {
				continue
			}
		}
		placed[r.ItemID] = true
	}
	if wsID != 0 {
		rows, err := e.WorkspaceItems(wsID)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			if r.State == "active" && r.PlacementID != 0 {
				placed[r.ItemID] = true
			}
		}
	}
	var out []suggest.Item
	for _, kind := range []string{"skill", "rule"} {
		list, err := e.Catalog.Items(catalog.ItemFilter{Kind: kind})
		if err != nil {
			return nil, err
		}
		for _, it := range list {
			id := suggest.LegacyID(it.Kind, it.Key, it.Name)
			if id == "" || (kind == "skill" && it.Key != "skill:"+it.Name) {
				continue
			}
			out = append(out, suggest.Item{Kind: kind, Key: it.Key, ID: id, Description: it.Description, Placed: placed[it.ID]})
		}
	}
	return out, nil
}
