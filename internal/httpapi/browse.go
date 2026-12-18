package httpapi

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/yw0nam/yui-memory/internal/model"
)

func (s *Server) handleListNotes(w http.ResponseWriter, r *http.Request) {
	principal, err := principalFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	params := r.URL.Query()
	if params.Has("character") {
		writeError(w, model.ErrInvalidInput)
		return
	}
	includeInvalid, err := parseBoolQuery(r, "include_invalid")
	if err != nil {
		writeError(w, err)
		return
	}
	limit, err := parseIntQuery(r, "limit")
	if err != nil {
		writeError(w, err)
		return
	}
	query := model.ListNotesQuery{
		Category:       model.Category(params.Get("category")),
		Glob:           params.Get("glob"),
		Status:         model.ProspectiveStatus(params.Get("status")),
		IncludeInvalid: includeInvalid,
		Scope:          model.Scope(params.Get("scope")),
		Sort:           model.ListSort(params.Get("sort")),
		Limit:          limit,
		Cursor:         params.Get("cursor"),
	}
	resp, err := s.svc.ListNotes(r.Context(), principal, query)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleGrep(w http.ResponseWriter, r *http.Request) {
	principal, err := principalFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var query model.GrepQuery
	if err := decodeJSON(r, &query); err != nil {
		writeError(w, err)
		return
	}
	resp, err := s.svc.GrepNotes(r.Context(), principal, query)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleGetNoteByPath(w http.ResponseWriter, r *http.Request) {
	principal, err := principalFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	params := r.URL.Query()
	rawPath := strings.TrimSpace(params.Get("path"))
	if rawPath == "" {
		writeError(w, model.ErrInvalidInput)
		return
	}
	confirm, err := parseBoolQuery(r, "confirm")
	if err != nil {
		writeError(w, err)
		return
	}
	startLine, err := parseIntQuery(r, "start_line")
	if err != nil {
		writeError(w, err)
		return
	}
	endLine, err := parseIntQuery(r, "end_line")
	if err != nil {
		writeError(w, err)
		return
	}
	view, err := s.svc.ReadNoteView(r.Context(), principal, rawPath, model.ReadNoteOptions{
		Character: params.Get("character"),
		Confirm:   confirm,
		StartLine: startLine,
		EndLine:   endLine,
		PathOnly:  true,
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func parseIntQuery(r *http.Request, name string) (int, error) {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		return 0, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return 0, model.ErrInvalidInput
	}
	return value, nil
}
