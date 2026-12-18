package httpapi

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/yw0nam/yui-memory/internal/model"
	"github.com/yw0nam/yui-memory/internal/vault"
)

func (s *Server) handleProbe(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleNotFound(w http.ResponseWriter, _ *http.Request) {
	writeError(w, model.ErrNotFound)
}

type recallRequest struct {
	Query            string           `json:"query"`
	Scope            model.Scope      `json:"scope"`
	Explicit         bool             `json:"explicit"`
	IncludeCrossRead bool             `json:"include_cross_read"`
	MaxTokens        int              `json:"max_tokens"`
	Categories       []model.Category `json:"categories"`
	ConfirmAskFirst  []string         `json:"confirm_ask_first"`
	Now              *time.Time       `json:"now"`
}

func (s *Server) handleRecall(w http.ResponseWriter, r *http.Request) {
	principal, err := principalFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var req recallRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	query := model.RecallQuery{
		Principal:        principal,
		Query:            req.Query,
		Scope:            req.Scope,
		Explicit:         req.Explicit,
		IncludeCrossRead: req.IncludeCrossRead,
		MaxTokens:        req.MaxTokens,
		Categories:       req.Categories,
		ConfirmAskFirst:  req.ConfirmAskFirst,
	}
	if req.Now != nil {
		query.Now = *req.Now
	}
	resp, err := s.svc.Recall(r.Context(), principal, query)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

type createNoteRequest struct {
	Category       model.Category          `json:"category"`
	RelPath        string                  `json:"rel_path"`
	Slug           string                  `json:"slug"`
	Title          string                  `json:"title"`
	Body           string                  `json:"body"`
	Tags           []string                `json:"tags"`
	Triggers       []string                `json:"triggers"`
	Supersedes     []string                `json:"supersedes"`
	RecallPolicy   model.RecallPolicy      `json:"recall_policy"`
	OccurredAt     *time.Time              `json:"occurred_at"`
	ValidAt        *time.Time              `json:"valid_at"`
	DueAt          *time.Time              `json:"due_at"`
	Status         model.ProspectiveStatus `json:"status"`
	AffectPAD      *model.AffectPAD        `json:"affect_pad"`
	AffectResolved *bool                   `json:"affect_resolved"`
	ResolutionNote string                  `json:"resolution_note"`
}

func (s *Server) handleCreateNote(w http.ResponseWriter, r *http.Request) {
	principal, err := principalFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var req createNoteRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	note, err := s.svc.CreateNote(r.Context(), principal, vault.CreateNoteRequest{
		Category:       req.Category,
		RelPath:        req.RelPath,
		Slug:           req.Slug,
		Title:          req.Title,
		Body:           req.Body,
		Tags:           req.Tags,
		Triggers:       req.Triggers,
		Supersedes:     req.Supersedes,
		RecallPolicy:   req.RecallPolicy,
		OccurredAt:     req.OccurredAt,
		ValidAt:        req.ValidAt,
		DueAt:          req.DueAt,
		Status:         req.Status,
		AffectPAD:      req.AffectPAD,
		AffectResolved: req.AffectResolved,
		ResolutionNote: req.ResolutionNote,
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, note.View())
}

func (s *Server) handleGetNote(w http.ResponseWriter, r *http.Request) {
	principal, err := principalFrom(r)
	if err != nil {
		writeError(w, err)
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
	character := r.URL.Query().Get("character")
	view, err := s.svc.ReadNoteView(r.Context(), principal, r.PathValue("id"), model.ReadNoteOptions{
		Character: character,
		Confirm:   confirm,
		StartLine: startLine,
		EndLine:   endLine,
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

type patchNoteRequest struct {
	Mode           string     `json:"mode"`
	Body           *string    `json:"body"`
	Title          *string    `json:"title"`
	Tags           []string   `json:"tags"`
	Triggers       []string   `json:"triggers"`
	RecallPolicy   *string    `json:"recall_policy"`
	Status         *string    `json:"status"`
	DueAt          *time.Time `json:"due_at"`
	AffectResolved *bool      `json:"affect_resolved"`
	ResolutionNote *string    `json:"resolution_note"`
}

func (s *Server) handlePatchNote(w http.ResponseWriter, r *http.Request) {
	principal, err := principalFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var req patchNoteRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	patch := vault.UpdateNoteRequest{
		Mode:           req.Mode,
		Body:           req.Body,
		Title:          req.Title,
		Tags:           req.Tags,
		Triggers:       req.Triggers,
		DueAt:          req.DueAt,
		AffectResolved: req.AffectResolved,
		ResolutionNote: req.ResolutionNote,
	}
	if req.RecallPolicy != nil {
		policyValue := model.RecallPolicy(*req.RecallPolicy)
		patch.RecallPolicy = &policyValue
	}
	if req.Status != nil {
		statusValue := model.ProspectiveStatus(*req.Status)
		patch.Status = &statusValue
	}
	note, err := s.svc.UpdateNote(r.Context(), principal, r.PathValue("id"), patch)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, note.View())
}

func (s *Server) handleDeleteNote(w http.ResponseWriter, r *http.Request) {
	principal, err := principalFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	hardDelete, err := parseBoolQuery(r, "hard_delete")
	if err != nil {
		writeError(w, err)
		return
	}
	result, err := s.svc.DeleteNote(r.Context(), principal, r.PathValue("id"), hardDelete)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleDream(w http.ResponseWriter, r *http.Request) {
	principal, err := principalFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	report, err := s.svc.RunDream(r.Context(), principal)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, report)
}

func (s *Server) handleGetWatermark(w http.ResponseWriter, r *http.Request) {
	principal, err := principalFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	watermark, err := s.svc.GetWatermark(r.Context(), principal, r.PathValue("source"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, watermark)
}

type watermarkRequest struct {
	Cursor     string `json:"cursor"`
	LastTurnID string `json:"last_turn_id"`
}

func (s *Server) handlePutWatermark(w http.ResponseWriter, r *http.Request) {
	principal, err := principalFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var req watermarkRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	if strings.TrimSpace(req.Cursor) == "" {
		writeError(w, model.ErrInvalidInput)
		return
	}
	watermark, err := s.svc.SetWatermark(r.Context(), principal, model.Watermark{
		Source:     r.PathValue("source"),
		Cursor:     req.Cursor,
		LastTurnID: req.LastTurnID,
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, watermark)
}

func (s *Server) handleRebuild(w http.ResponseWriter, r *http.Request) {
	principal, err := principalFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	result, err := s.svc.RebuildIndex(r.Context(), principal)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func parseBoolQuery(r *http.Request, name string) (bool, error) {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		return false, nil
	}
	value, err := strconv.ParseBool(raw)
	if err != nil {
		return false, model.ErrInvalidInput
	}
	return value, nil
}
