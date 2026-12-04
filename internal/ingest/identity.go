package ingest

import (
	"errors"
	"path"

	"appraisal/internal/catalog"
)

var errNoWorkspace = errors.New("project item without a workspace path")

type place struct {
	Global                        bool
	Remote, WorkspaceKey, RelPath string
}

func itemKey(kind, name string, p place) (string, error) {
	if !p.Global && (p.RelPath == "" || (p.Remote == "" && p.WorkspaceKey == "")) {
		return "", errNoWorkspace
	}
	key := catalog.ItemKey(kind, name, catalog.Scope{Global: p.Global, Remote: p.Remote, WorkspaceKey: p.WorkspaceKey, RelPath: p.RelPath})
	if key == "" {
		return "", errNoWorkspace
	}
	return key, nil
}

func memoryRelPath(scopeRel, name string) string {
	return path.Join(scopeRel, ".claude", "memory", name)
}
