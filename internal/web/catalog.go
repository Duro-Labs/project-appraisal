package web

import (
	"bytes"
	"errors"
	"net/http"
	"strconv"
	"unicode/utf8"

	"appraisal/internal/catalog"
	"appraisal/internal/environment"
)

func (s *Server) withCatalog(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.Catalog == nil {
			http.Error(w, "catalog not open", http.StatusServiceUnavailable)
			return
		}
		next(w, r)
	}
}

func (s *Server) withEnv(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.Env == nil {
			http.Error(w, "environment not open", http.StatusServiceUnavailable)
			return
		}
		next(w, r)
	}
}

func idParam(w http.ResponseWriter, raw string) (int64, bool) {
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, "bad id", http.StatusBadRequest)
		return 0, false
	}
	return id, true
}

func catalogError(w http.ResponseWriter, err error) {
	if errors.Is(err, catalog.ErrNotFound) {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	http.Error(w, err.Error(), http.StatusInternalServerError)
}

func (s *Server) workspaces(w http.ResponseWriter, r *http.Request) {
	rows, err := s.Env.Workspaces()
	if err != nil {
		catalogError(w, err)
		return
	}
	activity, err := s.workspaceSessionTimes(rows)
	if err != nil {
		catalogError(w, err)
		return
	}
	for i := range rows {
		rows[i].LastSessionAt = activity[rows[i].ID]
	}
	writeJSON(w, rows)
}

func (s *Server) workspaceItems(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r.PathValue("id"))
	if !ok {
		return
	}
	rows, err := s.Env.WorkspaceItems(id)
	if err != nil {
		catalogError(w, err)
		return
	}
	writeJSON(w, rows)
}

func (s *Server) suggestions(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r.PathValue("id"))
	if !ok {
		return
	}
	out, err := s.Env.Suggestions(id, s.TagsFile)
	if errors.Is(err, environment.ErrSuggestGlobal) {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err != nil {
		catalogError(w, err)
		return
	}
	writeJSON(w, out)
}

func (s *Server) catalogItems(w http.ResponseWriter, r *http.Request) {
	var sourceID int64
	if raw := r.URL.Query().Get("origin"); raw != "" {
		var err error
		sourceID, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || sourceID < 0 {
			http.Error(w, "bad origin", http.StatusBadRequest)
			return
		}
	}
	rows, err := s.Env.CatalogItems(catalog.ItemFilter{Kind: r.URL.Query().Get("kind"), Tool: r.URL.Query().Get("tool"), SourceID: sourceID})
	if err != nil {
		catalogError(w, err)
		return
	}
	workspaces, err := s.Catalog.Workspaces()
	if err != nil {
		catalogError(w, err)
		return
	}
	activity, err := s.workspaceSessionTimes(workspaces)
	if err != nil {
		catalogError(w, err)
		return
	}
	keys, err := s.Catalog.ItemWorkspaceKeys()
	if err != nil {
		catalogError(w, err)
		return
	}
	byKey := map[string]int64{}
	for _, workspace := range workspaces {
		byKey[workspace.Key] = workspace.ID
	}
	for i := range rows {
		for _, key := range keys[rows[i].ID] {
			if at := activity[byKey[key]]; at.After(rows[i].LastSessionAt) {
				rows[i].LastSessionAt = at
			}
		}
	}
	writeJSON(w, rows)
}

func (s *Server) sources(w http.ResponseWriter, r *http.Request) {
	rows, err := s.Catalog.Sources()
	if err != nil {
		catalogError(w, err)
		return
	}
	writeJSON(w, rows)
}

func (s *Server) item(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r.PathValue("id"))
	if !ok {
		return
	}
	detail, err := s.Env.Item(id)
	if err != nil {
		catalogError(w, err)
		return
	}
	writeJSON(w, detail)
}

func (s *Server) diff(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(w, r.PathValue("id"))
	if !ok {
		return
	}
	a, ok := idParam(w, r.URL.Query().Get("a"))
	if !ok {
		return
	}
	b, ok := idParam(w, r.URL.Query().Get("b"))
	if !ok {
		return
	}
	diff, err := s.Catalog.Diff(id, a, b)
	if err != nil {
		catalogError(w, err)
		return
	}
	writeJSON(w, diff)
}

func (s *Server) blob(w http.ResponseWriter, r *http.Request) {
	body, absent, err := s.Catalog.Blob(r.PathValue("sha"))
	if err != nil {
		catalogError(w, err)
		return
	}
	if absent {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	if utf8.Valid(body) && bytes.IndexByte(body, 0) < 0 {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	} else {
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	w.Write(body)
}
