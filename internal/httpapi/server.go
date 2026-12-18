package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/yw0nam/yui-memory/internal/model"
	"github.com/yw0nam/yui-memory/internal/policy"
	"github.com/yw0nam/yui-memory/internal/service"
)

const maxBodyBytes = 2 << 20

var errPayloadTooLarge = errors.New("payload too large")

type Server struct {
	svc     *service.Service
	auth    *policy.Authenticator
	logger  *slog.Logger
	handler http.Handler
}

func NewServer(svc *service.Service, auth *policy.Authenticator, mcpHandler http.Handler, logger *slog.Logger) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	s := &Server{svc: svc, auth: auth, logger: logger}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /livez", s.handleProbe)
	mux.HandleFunc("GET /readyz", s.handleProbe)

	register := func(pattern string, handler http.HandlerFunc) {
		mux.Handle(pattern, s.authMiddleware(handler))
	}
	register("POST /v1/recall", s.handleRecall)
	register("POST /v1/notes", s.handleCreateNote)
	register("GET /v1/notes", s.handleListNotes)
	register("GET /v1/notes/by-path", s.handleGetNoteByPath)
	register("GET /v1/notes/{id}", s.handleGetNote)
	register("POST /v1/grep", s.handleGrep)
	register("PATCH /v1/notes/{id}", s.handlePatchNote)
	register("DELETE /v1/notes/{id}", s.handleDeleteNote)
	register("POST /v1/dream", s.handleDream)
	register("GET /v1/watermarks/{source}", s.handleGetWatermark)
	register("PUT /v1/watermarks/{source}", s.handlePutWatermark)
	register("POST /v1/index/rebuild", s.handleRebuild)
	if mcpHandler != nil {
		mux.Handle("/mcp", s.authMiddleware(mcpHandler))
	}
	mux.HandleFunc("/", s.handleNotFound)
	s.handler = limitBody(s.logMiddleware(mux))
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.handler.ServeHTTP(w, r)
}

type logFields struct {
	character string
}

type logFieldsKey struct{}

func fieldsFromContext(ctx context.Context) *logFields {
	fields, _ := ctx.Value(logFieldsKey{}).(*logFields)
	return fields
}

func (s *Server) logMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		fields := &logFields{}
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		ctx := context.WithValue(r.Context(), logFieldsKey{}, fields)
		next.ServeHTTP(sw, r.WithContext(ctx))
		attrs := []any{
			"method", r.Method,
			"path", r.URL.Path,
			"status", sw.status,
			"latency_ms", time.Since(start).Milliseconds(),
			"character", fields.character,
		}
		switch {
		case sw.status >= 500:
			code := sw.errorCode
			if code == "" {
				code = "internal_error"
			}
			s.logger.Error("http_request", append(attrs, "error_code", code)...)
		case r.URL.Path == "/livez" || r.URL.Path == "/readyz":
			s.logger.Debug("http_request", attrs...)
		default:
			s.logger.Info("http_request", attrs...)
		}
	})
}

func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := strings.TrimSpace(r.Header.Get("X-API-Key"))
		if token == "" {
			parts := strings.SplitN(strings.TrimSpace(r.Header.Get("Authorization")), " ", 2)
			if len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") {
				token = strings.TrimSpace(parts[1])
			}
		}
		principal, err := s.auth.AuthenticateToken(token)
		if err != nil {
			writeError(w, err)
			return
		}
		if fields := fieldsFromContext(r.Context()); fields != nil {
			fields.character = principal.Character
		}
		next.ServeHTTP(w, r.WithContext(policy.WithPrincipal(r.Context(), principal)))
	})
}

func limitBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil {
			r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
		}
		next.ServeHTTP(w, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	status    int
	wrote     bool
	errorCode string
}

func (w *statusWriter) recordErrorCode(code string) {
	w.errorCode = code
}

func (w *statusWriter) WriteHeader(code int) {
	if !w.wrote {
		w.status = code
		w.wrote = true
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(data []byte) (int, error) {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(data)
}

func (w *statusWriter) Flush() {
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (w *statusWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

type errorEnvelope struct {
	Error errorBody `json:"error"`
}

type errorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	data, err := json.Marshal(value)
	if err != nil {
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

func writeError(w http.ResponseWriter, err error) {
	status, code := statusAndCode(err)
	if recorder, ok := w.(interface{ recordErrorCode(string) }); ok {
		recorder.recordErrorCode(code)
	}
	message := err.Error()
	if status == http.StatusInternalServerError {
		message = "internal server error"
	}
	writeJSON(w, status, errorEnvelope{Error: errorBody{Code: code, Message: message}})
}

func statusAndCode(err error) (int, string) {
	switch {
	case errors.Is(err, model.ErrUnauthorized):
		return http.StatusUnauthorized, "unauthorized"
	case errors.Is(err, model.ErrSoulReadOnly):
		return http.StatusForbidden, "soul_read_only"
	case errors.Is(err, model.ErrCrossWriteForbidden):
		return http.StatusForbidden, "cross_write_forbidden"
	case errors.Is(err, model.ErrPathEscape):
		return http.StatusForbidden, "path_escape"
	case errors.Is(err, model.ErrForbidden):
		return http.StatusForbidden, "forbidden"
	case errors.Is(err, model.ErrNotFound):
		return http.StatusNotFound, "not_found"
	case errors.Is(err, model.ErrConflict):
		return http.StatusConflict, "conflict"
	case errors.Is(err, model.ErrInvalidCategory):
		return http.StatusBadRequest, "invalid_category"
	case errors.Is(err, model.ErrInvalidFrontmatter):
		return http.StatusBadRequest, "invalid_frontmatter"
	case errors.Is(err, model.ErrInvalidInput):
		return http.StatusBadRequest, "invalid_input"
	case errors.Is(err, errPayloadTooLarge):
		return http.StatusRequestEntityTooLarge, "payload_too_large"
	default:
		return http.StatusInternalServerError, "internal_error"
	}
}

func decodeJSON(r *http.Request, dst any) error {
	if r.Body == nil {
		return model.ErrInvalidInput
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return errPayloadTooLarge
		}
		return model.ErrInvalidInput
	}
	return nil
}

func principalFrom(r *http.Request) (model.Principal, error) {
	p, ok := policy.PrincipalFromContext(r.Context())
	if !ok || p.Character == "" {
		return model.Principal{}, model.ErrUnauthorized
	}
	return p, nil
}
