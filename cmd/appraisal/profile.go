package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"appraisal/internal/api"
	"appraisal/internal/catalog"
	"appraisal/internal/environment"
)

type profileItem struct {
	Key   string
	Tools []string
}

type profile struct {
	Name  string
	Items []profileItem
}

var profileName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)

func profilePath(data, name string) (string, error) {
	if !profileName.MatchString(name) {
		return "", fmt.Errorf("profile name %q: use lowercase letters, digits, dot, dash or underscore", name)
	}
	return filepath.Join(data, "profiles", name+".json"), nil
}

func readProfile(data, name string) (profile, error) {
	var p profile
	path, err := profilePath(data, name)
	if err != nil {
		return p, err
	}
	body, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return p, fmt.Errorf("no profile %q; see `appraisal env profile list`", name)
	}
	if err != nil {
		return p, err
	}
	return p, json.Unmarshal(body, &p)
}

// runProfile handles `env profile list|show|save|apply|remove`.
func runProfile(e *environment.Env, data string, pos []string, dry bool, w io.Writer) error {
	sub := pos[0]
	need := map[string]int{"list": 1, "show": 2, "save": 3, "apply": 3, "remove": 3}
	n, ok := need[sub]
	if !ok || len(pos) != n {
		return fmt.Errorf("env profile list | show NAME | save NAME WORKSPACE | apply NAME WORKSPACE | remove NAME WORKSPACE")
	}
	switch sub {
	case "list":
		files, _ := filepath.Glob(filepath.Join(data, "profiles", "*.json"))
		for _, f := range files {
			p, err := readProfile(data, strings.TrimSuffix(filepath.Base(f), ".json"))
			if err != nil {
				return err
			}
			fmt.Fprintf(w, "%s  %d items\n", p.Name, len(p.Items))
		}
		return nil
	case "show":
		p, err := readProfile(data, pos[1])
		if err != nil {
			return err
		}
		for _, it := range p.Items {
			fmt.Fprintf(w, "%s  %s\n", it.Key, strings.Join(it.Tools, ","))
		}
		return nil
	}
	ws, err := workspaceFor(e, pos[2])
	if err != nil {
		return err
	}
	placed, err := activePlacements(e, ws)
	if err != nil {
		return err
	}
	if sub == "save" {
		path, err := profilePath(data, pos[1])
		if err != nil {
			return err
		}
		p := profile{Name: pos[1], Items: []profileItem{}}
		for key, tools := range placed {
			p.Items = append(p.Items, profileItem{Key: key, Tools: tools})
		}
		sortProfile(&p)
		body, err := json.MarshalIndent(p, "", "  ")
		if err != nil {
			return err
		}
		if dry {
			fmt.Fprintf(w, "would save %d items as %s\nDRY RUN — nothing changed; re-run with --apply\n", len(p.Items), path)
			return nil
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, append(body, '\n'), 0o644); err != nil {
			return err
		}
		fmt.Fprintf(w, "saved %d items as %s\n", len(p.Items), path)
		return nil
	}
	p, err := readProfile(data, pos[1])
	if err != nil {
		return err
	}
	info, err := e.Catalog.WorkspaceInfo(ws)
	if err != nil {
		return err
	}
	for _, it := range p.Items {
		id, err := e.Catalog.ItemIDByKey(it.Key)
		if errors.Is(err, catalog.ErrNotFound) {
			fmt.Fprintf(w, "missing  %s: not in this catalog\n", it.Key)
			continue
		}
		if err != nil {
			return err
		}
		_, here := placed[it.Key]
		req := api.ActionRequest{ItemID: id, WorkspaceID: ws, Tools: it.Tools, DryRun: dry}
		switch {
		case sub == "apply" && here, sub == "remove" && !here:
			continue
		case sub == "remove":
			req.Action, req.Tools = api.ActionDeactivate, nil
		case info.Global:
			req.Action, req.WorkspaceID = api.ActionMakeGlobal, 0
		default:
			req.Action = api.ActionAddToProject
		}
		res, err := e.Do(req)
		if err != nil {
			return fmt.Errorf("%s: %w", it.Key, err)
		}
		verb := map[string]string{"apply": "place", "remove": "remove"}[sub]
		switch {
		case res.Refused != "":
			fmt.Fprintf(w, "kept     %s: %s\n", it.Key, res.Refused)
		case dry:
			fmt.Fprintf(w, "would %s %s\n", verb, it.Key)
		default:
			fmt.Fprintf(w, "%sd %s\n", strings.TrimSuffix(verb, "e"), it.Key)
		}
	}
	if dry {
		fmt.Fprintln(w, "DRY RUN — nothing changed; re-run with --apply")
	}
	return nil
}

func activePlacements(e *environment.Env, ws int64) (map[string][]string, error) {
	placements, err := e.Catalog.Placements(catalog.PlacementFilter{WorkspaceID: ws})
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, p := range placements {
		if p.State != "active" {
			continue
		}
		info, err := e.Catalog.ItemInfo(p.ItemID)
		if err != nil {
			return nil, err
		}
		out[info.Key] = p.Tools
	}
	return out, nil
}

func sortProfile(p *profile) {
	slices.SortFunc(p.Items, func(a, b profileItem) int { return strings.Compare(a.Key, b.Key) })
}
