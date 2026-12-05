package environment

import (
	"os"
	"slices"
	"strings"
	"time"

	"appraisal/internal/api"
	"appraisal/internal/catalog"
)

func (e *Env) WorkspaceItems(workspaceID int64) ([]api.WorkspaceItem, error) {
	rows, err := e.Catalog.WorkspaceItems(workspaceID)
	if err != nil {
		return nil, err
	}
	out := make([]api.WorkspaceItem, 0, len(rows))
	for _, row := range rows {
		if slices.Contains([]string{"unmanaged", "not_ingested", "builtin"}, row.State) {
			alive := false
			for _, path := range row.Paths {
				if _, err := os.Lstat(path); err == nil {
					alive = true
					break
				}
			}
			if !alive {
				continue
			}
		}
		out = append(out, row)
	}
	placements, err := e.Catalog.Placements(catalog.PlacementFilter{WorkspaceID: workspaceID})
	if err != nil {
		return nil, err
	}
	for _, p := range placements {
		index := slices.IndexFunc(out, func(row api.WorkspaceItem) bool { return row.ItemID == p.ItemID })
		if index < 0 {
			detail, err := e.Catalog.Item(p.ItemID)
			if err != nil {
				return nil, err
			}
			out = append(out, api.WorkspaceItem{ItemID: p.ItemID, Kind: detail.Item.Kind, Name: detail.Item.Name, Description: detail.Item.Description, Tools: detail.Item.Tools, Paths: []string{}})
			index = len(out) - 1
		}
		row := &out[index]
		row.PlacementID, row.VersionID = p.ID, p.VersionID
		row.State = p.State
		if p.State == "active" {
			drift, err := e.Drift(p.ID)
			if err != nil {
				return nil, err
			}
			if len(drift) > 0 {
				row.State = "drift"
			}
			if row.Kind == "plugin" {
				if row.Paths, err = e.settingPaths(p.ID, 0); err != nil {
					return nil, err
				}
				continue
			}
			if row.Kind == "rule" {
				targets, err := e.ruleTargets(p.ID)
				if err != nil {
					return nil, err
				}
				if len(targets) > 0 {
					row.Paths = targets
					continue
				}
			}
			if row.Kind == "hook" {
				entries, err := e.Catalog.ConfigEntries(p.ID)
				if err != nil {
					return nil, err
				}
				row.Paths = []string{}
				for _, entry := range entries {
					if entry.Active && !slices.Contains(row.Paths, entry.Config) {
						row.Paths = append(row.Paths, entry.Config)
					}
				}
				slices.Sort(row.Paths)
				continue
			}
			projections, err := e.Catalog.Projections(p.ID)
			if err != nil {
				return nil, err
			}
			roots := []string{}
			for _, projection := range projections {
				root := projection.Root
				if row.Kind == "memory" {
					root = projection.Path
				}
				if !slices.Contains(roots, root) {
					roots = append(roots, root)
				}
			}
			slices.Sort(roots)
			paths := slices.Clone(roots)
			for _, path := range row.Paths {
				under := false
				for _, root := range roots {
					if path == root || strings.HasPrefix(path, root+string(os.PathSeparator)) {
						under = true
						break
					}
				}
				if !under {
					paths = append(paths, path)
				}
			}
			row.Paths = paths
		}
	}
	if out, err = e.overlayExclusions(workspaceID, out); err != nil {
		return nil, err
	}
	slices.SortFunc(out, func(a, b api.WorkspaceItem) int { return compareOverlay(a.Kind, a.Name, b.Kind, b.Name) })
	return out, nil
}

func compareOverlay(aKind, aName, bKind, bName string) int {
	rank := func(kind string) int {
		i := slices.Index([]string{"skill", "rule", "memory", "hook", "plugin"}, kind)
		if i < 0 {
			return 5
		}
		return i
	}
	if a, b := rank(aKind), rank(bKind); a != b {
		return a - b
	}
	if a, b := strings.ToLower(aName), strings.ToLower(bName); a != b {
		return strings.Compare(a, b)
	}
	return strings.Compare(aKind, bKind)
}

func (e *Env) Workspaces() ([]api.Workspace, error) {
	workspaces, err := e.Catalog.Workspaces()
	if err != nil {
		return nil, err
	}
	for i := range workspaces {
		ws := &workspaces[i]
		ws.Counts = map[string]int{}
		items, err := e.WorkspaceItems(ws.ID)
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			if item.State != "builtin" {
				ws.Counts[item.Kind]++
			}
		}
		takeovers, err := e.Catalog.Takeovers(ws.ID)
		if err != nil {
			return nil, err
		}
		ws.TakenOver = map[string]time.Time{}
		for _, takeover := range takeovers {
			ws.TakenOver[takeover.Kind] = time.Unix(takeover.At, 0)
		}
	}
	return workspaces, nil
}

func (e *Env) Item(id int64) (api.ItemDetail, error) {
	detail, err := e.Catalog.Item(id)
	if err != nil {
		return detail, err
	}
	detail.Placements = []api.Placement{}
	info, err := e.Catalog.ItemInfo(id)
	if err != nil {
		return detail, err
	}
	detail.Capabilities = kindCapabilities(info.Kind)
	src, err := e.sourceStatus(info)
	if err != nil {
		return detail, err
	}
	detail.Source, detail.SourceState, detail.SourceError, detail.SourceVersionID = src.Path, src.State, src.Err, src.VersionID
	placements, err := e.Catalog.Placements(catalog.PlacementFilter{ItemID: id})
	if err != nil {
		return detail, err
	}
	for _, p := range placements {
		ws, err := e.Catalog.WorkspaceInfo(p.WorkspaceID)
		if err != nil {
			return detail, err
		}
		locations, roots := []string{}, []string{}
		ruleRoots, err := e.ruleTargets(p.ID)
		if err != nil {
			return detail, err
		}
		if info.Kind == "rule" && len(ruleRoots) > 0 {
			locations, roots = slices.Clone(p.Tools), ruleRoots
		} else if info.Kind == "plugin" {
			locations = slices.Clone(p.Tools)
			if roots, err = e.settingPaths(p.ID, 0); err != nil {
				return detail, err
			}
		} else if info.Kind == "hook" {
			locations = slices.Clone(p.Tools)
			entries, err := e.Catalog.ConfigEntries(p.ID)
			if err != nil {
				return detail, err
			}
			for _, entry := range entries {
				if entry.Active && !slices.Contains(roots, entry.Config) {
					roots = append(roots, entry.Config)
				}
			}
		} else {
			projection, err := e.Catalog.Projections(p.ID)
			if err != nil {
				return detail, err
			}
			for _, row := range projection {
				if !slices.Contains(locations, row.Location) {
					locations = append(locations, row.Location)
				}
				root := row.Root
				if info.Kind == "memory" {
					root = row.Path
				}
				if !slices.Contains(roots, root) {
					roots = append(roots, root)
				}
			}
		}
		slices.Sort(locations)
		slices.Sort(roots)
		drift, err := e.Drift(p.ID)
		if err != nil {
			return detail, err
		}
		state := p.State
		if state == "active" && len(drift) > 0 {
			state = "drift"
		}
		detail.Placements = append(detail.Placements, api.Placement{ID: p.ID, WorkspaceID: ws.ID, VersionID: p.VersionID, Workspace: ws.Name, State: state, Tools: p.Tools, Locations: locations, Paths: roots, Drift: drift, Follow: !p.Pinned, Behind: behind(src, p)})
	}
	if detail.Exclusions, err = e.itemExclusions(id); err != nil {
		return detail, err
	}
	detail.FoundIn = []api.FoundIn{}
	workspaces, err := e.Catalog.Workspaces()
	if err != nil {
		return detail, err
	}
	for _, ws := range workspaces {
		items, err := e.WorkspaceItems(ws.ID)
		if err != nil {
			return detail, err
		}
		for _, item := range items {
			if item.ItemID == id {
				detail.FoundIn = append(detail.FoundIn, api.FoundIn{WorkspaceID: ws.ID, Workspace: ws.Name, State: item.State, Paths: item.Paths})
			}
		}
	}
	return detail, nil
}
