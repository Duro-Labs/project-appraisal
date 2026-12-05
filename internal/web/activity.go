package web

import (
	"path/filepath"
	"strings"
	"time"

	"appraisal/internal/api"
)

func (s *Server) workspaceSessionTimes(workspaces []api.Workspace) (map[int64]time.Time, error) {
	sessions, err := s.Store.Sessions()
	if err != nil {
		return nil, err
	}
	activity := map[int64]time.Time{}
	for _, session := range sessions {
		if session.Cwd == "" {
			continue
		}
		cwd := filepath.Clean(session.Cwd)
		var workspaceID int64
		longest := -1
		for _, workspace := range workspaces {
			if workspace.Global {
				continue
			}
			for _, path := range workspace.Paths {
				root := filepath.Clean(path)
				rel, err := filepath.Rel(root, cwd)
				if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
					continue
				}
				if len(root) > longest || len(root) == longest && workspace.ID < workspaceID {
					workspaceID, longest = workspace.ID, len(root)
				}
			}
		}
		if longest < 0 {
			continue
		}
		at := session.EndedAt
		if at.Before(session.StartedAt) {
			at = session.StartedAt
		}
		if at.After(activity[workspaceID]) {
			activity[workspaceID] = at
		}
	}
	return activity, nil
}
