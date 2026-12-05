package web

import (
	"encoding/json"
	"errors"
	"net/http"

	"appraisal/internal/api"
	"appraisal/internal/catalog"
	"appraisal/internal/environment"
)

func (s *Server) actions(w http.ResponseWriter, r *http.Request) {
	if !sameOriginJSON(w, r) {
		return
	}
	var req api.ActionRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(&req); err != nil {
		http.Error(w, "bad JSON", http.StatusBadRequest)
		return
	}
	res, err := s.Env.Do(req)
	switch {
	case errors.Is(err, environment.ErrBadRequest):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case errors.Is(err, catalog.ErrNotFound):
		http.Error(w, err.Error(), http.StatusNotFound)
	case err != nil:
		http.Error(w, err.Error(), http.StatusInternalServerError)
	default:
		writeJSON(w, res)
	}
}

func (s *Server) backups(w http.ResponseWriter, r *http.Request) {
	runs, err := s.Env.BackupRuns()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if runs == nil {
		runs = []api.BackupRun{}
	}
	writeJSON(w, runs)
}

func (s *Server) capabilities(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.Env.Capabilities())
}
