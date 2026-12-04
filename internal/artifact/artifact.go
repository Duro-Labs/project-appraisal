package artifact

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/Duro-Labs/project-appraisal/agent-inventory/scan"
)

type (
	Config = scan.Config
	Item   = scan.Item
)

const maxContent = scan.MaxContent

var (
	ErrNotFound       = errors.New("item not found")
	ErrConflict       = errors.New("file changed since it was opened")
	ErrReadOnly       = errors.New("item is read-only")
	ErrTooLarge       = scan.ErrTooLarge
	ErrInvalidContent = errors.New("invalid JSON or TOML")
)

func List(cfg Config) ([]Item, error) { return scan.List(cfg) }

func under(root string, parts ...string) string {
	if root == "" {
		return ""
	}
	return filepath.Join(append([]string{root}, parts...)...)
}

func hash(content []byte) string { return scan.Hash(content) }

// ForQuery adds the folder a path query names to the workspaces, as Search lists it.
func ForQuery(cfg Config, query string) Config {
	if dir := pathQuery(strings.TrimSpace(query)); dir != "" {
		cfg.Workspaces = append(slices.Clone(cfg.Workspaces), dir)
	}
	return cfg
}

func Search(cfg Config, query string) ([]Item, error) {
	query = strings.TrimSpace(query)
	dir := pathQuery(query)
	cfg = ForQuery(cfg, query)
	items, err := List(cfg)
	if err != nil || query == "" {
		return items, err
	}
	applyProjectSettings(items, cfg, dir)
	query = strings.ToLower(query)
	filtered := items[:0]
	for _, item := range items {
		if item.Global {
			filtered = append(filtered, item)
			continue
		}
		if dir != "" && (item.Scope == dir || strings.HasPrefix(item.Scope, dir+string(filepath.Separator))) {
			filtered = append(filtered, item)
			continue
		}
		metadata := item.Name + " " + item.Path + " " + item.Scope + " " + item.Provider + " " + item.Kind
		if strings.Contains(strings.ToLower(metadata), query) {
			filtered = append(filtered, item)
			continue
		}
		body, err := os.ReadFile(item.Path)
		if err == nil && len(body) <= maxContent && strings.Contains(strings.ToLower(string(body)), query) {
			filtered = append(filtered, item)
		}
	}
	return filtered, nil
}

func Read(cfg Config, id string) (Item, string, error) {
	item, err := find(cfg, id)
	if err != nil {
		return Item{}, "", err
	}
	if item.Error != "" {
		if item.Error == ErrTooLarge.Error() {
			return item, "", ErrTooLarge
		}
		return item, "", errors.New(item.Error)
	}
	body, err := os.ReadFile(item.Path)
	if err != nil {
		return item, "", err
	}
	if len(body) > maxContent {
		return item, "", ErrTooLarge
	}
	item.Hash = hash(body)
	return item, string(body), nil
}

func Save(cfg Config, id, expectedHash, content string) error {
	item, _, err := Read(cfg, id)
	if err != nil {
		return err
	}
	if !item.Editable {
		return ErrReadOnly
	}
	if item.Hash != expectedHash {
		return ErrConflict
	}
	if len(content) > maxContent {
		return ErrTooLarge
	}
	if filepath.Ext(item.Path) == ".json" && !json.Valid([]byte(content)) {
		return ErrInvalidContent
	}
	if filepath.Ext(item.Path) == ".toml" {
		var parsed map[string]any
		if _, err := toml.Decode(content, &parsed); err != nil {
			return ErrInvalidContent
		}
	}
	info, err := os.Lstat(item.Path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return ErrReadOnly
	}
	tmp, err := os.CreateTemp(filepath.Dir(item.Path), ".appraisal-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(info.Mode().Perm()); err != nil {
		tmp.Close()
		return err
	}
	if _, err := io.WriteString(tmp, content); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), item.Path)
}

func Delete(cfg Config, id, expectedHash string) error {
	item, _, err := Read(cfg, id)
	if err != nil {
		return err
	}
	if !item.Deletable {
		return ErrReadOnly
	}
	if item.Hash != expectedHash {
		return ErrConflict
	}
	return os.Remove(item.Path)
}

func find(cfg Config, id string) (Item, error) {
	cfg.KeepCopies = true
	items, err := List(cfg)
	if err != nil {
		return Item{}, err
	}
	for _, item := range items {
		if item.ID == id {
			return item, nil
		}
	}
	return Item{}, ErrNotFound
}
