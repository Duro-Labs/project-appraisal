package catalog

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"appraisal/internal/api"
)

var ErrNotFound = errors.New("not found")

type ItemFilter struct {
	Kind, Tool string
	SourceID   int64
}

func (c *Catalog) Workspaces() ([]api.Workspace, error) {
	rows, err := c.db.Query(`SELECT w.id, w.key, w.name, w.remote FROM catalog_workspaces w
		WHERE w.key='global' OR EXISTS (SELECT 1 FROM catalog_workspace_paths p WHERE p.workspace_id=w.id)
		ORDER BY w.key='global' DESC, lower(w.name), w.key`)
	if err != nil {
		return nil, err
	}
	var out []api.Workspace
	for rows.Next() {
		var workspace api.Workspace
		if err := rows.Scan(&workspace.ID, &workspace.Key, &workspace.Name, &workspace.Remote); err != nil {
			rows.Close()
			return nil, err
		}
		workspace.Global = workspace.Key == "global"
		workspace.Paths = []string{}
		workspace.Counts = map[string]int{}
		workspace.TakenOver = map[string]time.Time{}
		out = append(out, workspace)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	for i := range out {
		out[i].Paths, err = c.WorkspacePaths(out[i].ID)
		if err != nil {
			return nil, err
		}
		if out[i].Paths == nil {
			out[i].Paths = []string{}
		}
		items, err := c.WorkspaceItems(out[i].ID)
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			if item.State != "builtin" {
				out[i].Counts[item.Kind]++
			}
		}
	}
	if out == nil {
		out = []api.Workspace{}
	}
	return out, nil
}

func (c *Catalog) WorkspaceItems(id int64) ([]api.WorkspaceItem, error) {
	rows, err := c.db.Query(`SELECT f.path, f.kind, f.name, f.builtin, f.reason, COALESCE(f.item_id,0), COALESCE(i.kind,''), COALESCE(i.name,''), COALESCE(i.description,''), COALESCE(i.tools,'[]')
		FROM catalog_findings f JOIN catalog_sources s ON s.id=f.source_id AND s.kind='scan'
		LEFT JOIN catalog_items i ON i.id=f.item_id WHERE f.workspace_id=? ORDER BY f.path, f.part`, id)
	if err != nil {
		return nil, err
	}
	out := []api.WorkspaceItem{}
	seen := map[string]int{}
	for rows.Next() {
		var path, kind, name, builtin, reason, itemKind, itemName, description, toolsJSON string
		var itemID int64
		if err := rows.Scan(&path, &kind, &name, &builtin, &reason, &itemID, &itemKind, &itemName, &description, &toolsJSON); err != nil {
			rows.Close()
			return nil, err
		}
		key := "p" + path
		if itemID != 0 {
			key = "i" + stringID(itemID)
		}
		if index, ok := seen[key]; ok {
			if !slices.Contains(out[index].Paths, path) {
				out[index].Paths = append(out[index].Paths, path)
			}
			continue
		}
		item := api.WorkspaceItem{ItemID: itemID, Kind: kind, Name: name, Reason: reason, Builtin: builtin, Paths: []string{path}, Tools: []string{}}
		switch {
		case itemID != 0:
			item.Kind, item.Name, item.Description, item.State = itemKind, itemName, description, "unmanaged"
			if err := json.Unmarshal([]byte(toolsJSON), &item.Tools); err != nil {
				rows.Close()
				return nil, err
			}
		case builtin != "":
			item.State = "builtin"
		default:
			item.State = "not_ingested"
		}
		seen[key] = len(out)
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	rows, err = c.db.Query(`SELECT i.id, i.kind, i.name, i.description, i.tools, o.path FROM catalog_items i
		JOIN catalog_versions v ON v.item_id=i.id JOIN catalog_origins o ON o.version_id=v.id
		WHERE o.workspace=(SELECT key FROM catalog_workspaces WHERE id=?)
		AND i.id NOT IN (SELECT f.item_id FROM catalog_findings f JOIN catalog_sources s ON s.id=f.source_id AND s.kind='scan' WHERE f.workspace_id=? AND f.item_id IS NOT NULL)
		ORDER BY i.id, o.path`, id, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var item api.WorkspaceItem
		var toolsJSON, originPath string
		if err := rows.Scan(&item.ItemID, &item.Kind, &item.Name, &item.Description, &toolsJSON, &originPath); err != nil {
			return nil, err
		}
		key := "i" + stringID(item.ItemID)
		if index, ok := seen[key]; ok {
			if !slices.Contains(out[index].Paths, originPath) {
				out[index].Paths = append(out[index].Paths, originPath)
			}
			continue
		}
		if err := json.Unmarshal([]byte(toolsJSON), &item.Tools); err != nil {
			return nil, err
		}
		if item.Tools == nil {
			item.Tools = []string{}
		}
		item.State = "found_here"
		item.Paths = []string{originPath}
		seen[key] = len(out)
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.SortFunc(out, func(a, b api.WorkspaceItem) int { return compareItems(a.Kind, a.Name, b.Kind, b.Name) })
	return out, nil
}

func stringID(id int64) string { return strconv.FormatInt(id, 10) }

func compareItems(aKind, aName, bKind, bName string) int {
	rank := func(kind string) int {
		for i, known := range []string{"skill", "rule", "memory", "hook", "plugin"} {
			if kind == known {
				return i
			}
		}
		return 5
	}
	if a, b := rank(aKind), rank(bKind); a != b {
		return a - b
	}
	if a, b := strings.ToLower(aName), strings.ToLower(bName); a != b {
		return strings.Compare(a, b)
	}
	return strings.Compare(aKind, bKind)
}

func (c *Catalog) Items(filter ItemFilter) ([]api.CatalogItem, error) {
	rows, err := c.db.Query(`SELECT i.id, i.key, i.kind, i.name, i.description, i.tools, COUNT(DISTINCT v.id),
		(SELECT json_group_array(DISTINCT s.label) FROM catalog_versions v2 JOIN catalog_origins o ON o.version_id=v2.id JOIN catalog_sources s ON s.id=o.source_id WHERE v2.item_id=i.id)
		FROM catalog_items i JOIN catalog_versions v ON v.item_id=i.id
		WHERE (?1='' OR i.kind=?1) AND (?2='' OR EXISTS (SELECT 1 FROM json_each(i.tools) WHERE value=?2))
		AND (?3=0 OR EXISTS (SELECT 1 FROM catalog_versions v3 JOIN catalog_origins o3 ON o3.version_id=v3.id WHERE v3.item_id=i.id AND o3.source_id=?3))
		GROUP BY i.id ORDER BY lower(i.name), i.kind`, filter.Kind, filter.Tool, filter.SourceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []api.CatalogItem{}
	for rows.Next() {
		var item api.CatalogItem
		var toolsJSON, originsJSON string
		if err := rows.Scan(&item.ID, &item.Key, &item.Kind, &item.Name, &item.Description, &toolsJSON, &item.Versions, &originsJSON); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(toolsJSON), &item.Tools); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(originsJSON), &item.Origins); err != nil {
			return nil, err
		}
		if item.Tools == nil {
			item.Tools = []string{}
		}
		if item.Origins == nil {
			item.Origins = []string{}
		}
		slices.Sort(item.Origins)
		out = append(out, item)
	}
	return out, rows.Err()
}

func (c *Catalog) ItemWorkspaceKeys() (map[int64][]string, error) {
	rows, err := c.db.Query(`SELECT DISTINCT v.item_id, o.workspace FROM catalog_versions v
		JOIN catalog_origins o ON o.version_id=v.id WHERE o.workspace!='' ORDER BY v.item_id, o.workspace`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]string{}
	for rows.Next() {
		var itemID int64
		var key string
		if err := rows.Scan(&itemID, &key); err != nil {
			return nil, err
		}
		out[itemID] = append(out[itemID], key)
	}
	return out, rows.Err()
}

func (c *Catalog) Sources() ([]api.Source, error) {
	rows, err := c.db.Query(`SELECT id, kind, label, host, user, path, updated_at, counts FROM catalog_sources ORDER BY kind, label`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []api.Source{}
	for rows.Next() {
		var source api.Source
		var updated int64
		var counts string
		if err := rows.Scan(&source.ID, &source.Kind, &source.Label, &source.Host, &source.User, &source.Path, &updated, &counts); err != nil {
			return nil, err
		}
		source.UpdatedAt = time.Unix(updated, 0)
		if err := json.Unmarshal([]byte(counts), &source.Counts); err != nil {
			return nil, err
		}
		if source.Counts == nil {
			source.Counts = map[string]int{}
		}
		out = append(out, source)
	}
	return out, rows.Err()
}

func (c *Catalog) Item(id int64) (api.ItemDetail, error) {
	detail := api.ItemDetail{Versions: []api.Version{}, FoundIn: []api.FoundIn{}, Bindings: []api.HookBinding{}, Placements: []api.Placement{}}
	var toolsJSON string
	err := c.db.QueryRow(`SELECT id, key, kind, name, description, tools FROM catalog_items WHERE id=?`, id).Scan(&detail.Item.ID, &detail.Item.Key, &detail.Item.Kind, &detail.Item.Name, &detail.Item.Description, &toolsJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return detail, ErrNotFound
	}
	if err != nil {
		return detail, err
	}
	if err := json.Unmarshal([]byte(toolsJSON), &detail.Item.Tools); err != nil {
		return detail, err
	}
	if detail.Item.Tools == nil {
		detail.Item.Tools = []string{}
	}
	items, err := c.Items(ItemFilter{})
	if err != nil {
		return detail, err
	}
	for _, item := range items {
		if item.ID == id {
			detail.Item.Versions, detail.Item.Origins = item.Versions, item.Origins
			break
		}
	}
	rows, err := c.db.Query(`SELECT id, digest, created_at, notes FROM catalog_versions WHERE item_id=? ORDER BY id`, id)
	if err != nil {
		return detail, err
	}
	for rows.Next() {
		var version api.Version
		var created int64
		var notes string
		if err := rows.Scan(&version.ID, &version.Digest, &created, &notes); err != nil {
			rows.Close()
			return detail, err
		}
		version.CreatedAt = time.Unix(created, 0)
		if err := json.Unmarshal([]byte(notes), &version.Notes); err != nil {
			rows.Close()
			return detail, err
		}
		if version.Notes == nil {
			version.Notes = []string{}
		}
		detail.Versions = append(detail.Versions, version)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return detail, err
	}
	rows.Close()
	for i := range detail.Versions {
		detail.Versions[i].Files, err = c.versionFiles(detail.Versions[i].ID)
		if err != nil {
			return detail, err
		}
		detail.Versions[i].Origins, err = c.versionOrigins(detail.Versions[i].ID)
		if err != nil {
			return detail, err
		}
	}
	workspaces, err := c.Workspaces()
	if err != nil {
		return detail, err
	}
	for _, workspace := range workspaces {
		items, err := c.WorkspaceItems(workspace.ID)
		if err != nil {
			return detail, err
		}
		for _, item := range items {
			if item.ItemID == id {
				detail.FoundIn = append(detail.FoundIn, api.FoundIn{WorkspaceID: workspace.ID, Workspace: workspace.Name, State: item.State, Paths: item.Paths})
			}
		}
	}
	rows, err = c.db.Query(`SELECT b.tool, b.workspace, b.config, b.event, b.matcher, b.entry, s.label FROM catalog_hook_bindings b JOIN catalog_sources s ON s.id=b.source_id WHERE b.item_id=? ORDER BY b.tool, b.event, b.config`, id)
	if err != nil {
		return detail, err
	}
	defer rows.Close()
	for rows.Next() {
		var binding api.HookBinding
		if err := rows.Scan(&binding.Tool, &binding.Workspace, &binding.Config, &binding.Event, &binding.Matcher, &binding.Entry, &binding.SourceLabel); err != nil {
			return detail, err
		}
		detail.Bindings = append(detail.Bindings, binding)
	}
	return detail, rows.Err()
}

func (c *Catalog) versionFiles(id int64) ([]api.VersionFile, error) {
	rows, err := c.db.Query(`SELECT f.path, f.mode, f.blob_sha, b.size, f.link, f.redacted, b.absent FROM catalog_version_files f JOIN catalog_blobs b ON b.sha=f.blob_sha WHERE f.version_id=? ORDER BY f.path`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []api.VersionFile{}
	for rows.Next() {
		var file api.VersionFile
		var redacted string
		if err := rows.Scan(&file.Path, &file.Mode, &file.SHA, &file.Size, &file.Link, &redacted, &file.Absent); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(redacted), &file.Redacted); err != nil {
			return nil, err
		}
		if file.Redacted == nil {
			file.Redacted = []string{}
		}
		out = append(out, file)
	}
	return out, rows.Err()
}

func (c *Catalog) versionOrigins(id int64) ([]api.Origin, error) {
	rows, err := c.db.Query(`SELECT o.source_id, s.kind, s.label, o.path, o.workspace FROM catalog_origins o JOIN catalog_sources s ON s.id=o.source_id WHERE o.version_id=? ORDER BY s.label, o.path`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []api.Origin{}
	for rows.Next() {
		var origin api.Origin
		if err := rows.Scan(&origin.SourceID, &origin.SourceKind, &origin.SourceLabel, &origin.Path, &origin.Workspace); err != nil {
			return nil, err
		}
		out = append(out, origin)
	}
	return out, rows.Err()
}

func (c *Catalog) Blob(sha string) ([]byte, bool, error) {
	var body []byte
	var absent bool
	err := c.db.QueryRow(`SELECT content, absent FROM catalog_blobs WHERE sha=?`, sha).Scan(&body, &absent)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, ErrNotFound
	}
	return body, absent, err
}
