package mcpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/yw0nam/yui-memory/internal/model"
	"github.com/yw0nam/yui-memory/internal/policy"
	"github.com/yw0nam/yui-memory/internal/service"
)

func NewHandler(svc *service.Service, version string) http.Handler {
	server := mcp.NewServer(&mcp.Implementation{
		Name:    "yui-memory",
		Version: version,
	}, nil)
	registerTools(server, svc)
	return mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return server
	}, &mcp.StreamableHTTPOptions{Stateless: true})
}

func registerTools(server *mcp.Server, svc *service.Service) {
	handlers := &tools{svc: svc}
	mcp.AddTool[recallInput, any](server, &mcp.Tool{
		Name:        "memory_recall",
		Description: `Ranked semantic search over long-term memories ("what do I know about X").`,
	}, handlers.recall)
	mcp.AddTool[listInput, any](server, &mcp.Tool{
		Name:        "memory_list",
		Description: "Browse note paths and metadata without content. Typical flow: memory_list/memory_grep -> memory_read.",
	}, handlers.list)
	mcp.AddTool[grepInput, any](server, &mcp.Tool{
		Name:        "memory_grep",
		Description: "Exact substring or RE2 regex search across note bodies, returning 1-based line numbers. Searches bodies only.",
	}, handlers.grep)
	mcp.AddTool[readInput, any](server, &mcp.Tool{
		Name:        "memory_read",
		Description: "Read one memory note by id or path, optionally a 1-based line range, with incoming backlinks. Provide either id or path.",
	}, handlers.read)
	mcp.AddTool[writeInput, any](server, &mcp.Tool{
		Name:        "memory_write",
		Description: "Write a new memory note.",
	}, handlers.write)
	mcp.AddTool[updateInput, any](server, &mcp.Tool{
		Name:        "memory_update",
		Description: "Update an existing memory note.",
	}, handlers.update)
	mcp.AddTool[forgetInput, any](server, &mcp.Tool{
		Name:        "memory_forget",
		Description: "Forget a memory note (soft invalidation by default).",
	}, handlers.forget)
}

type recallInput struct {
	Query            string   `json:"query"`
	Scope            string   `json:"scope,omitempty"`
	Explicit         bool     `json:"explicit,omitempty"`
	IncludeCrossRead bool     `json:"include_cross_read,omitempty"`
	MaxTokens        int      `json:"max_tokens,omitempty"`
	Categories       []string `json:"categories,omitempty"`
	ConfirmAskFirst  []string `json:"confirm_ask_first,omitempty"`
}

type readInput struct {
	ID        string `json:"id,omitempty"`
	Path      string `json:"path,omitempty"`
	StartLine int    `json:"start_line,omitempty"`
	EndLine   int    `json:"end_line,omitempty"`
	Confirm   bool   `json:"confirm,omitempty"`
	Character string `json:"character,omitempty"`
}

type writeInput struct {
	Category       string   `json:"category"`
	Slug           string   `json:"slug,omitempty"`
	Title          string   `json:"title"`
	Body           string   `json:"body"`
	Tags           []string `json:"tags,omitempty"`
	Triggers       []string `json:"triggers,omitempty"`
	Supersedes     []string `json:"supersedes,omitempty"`
	RecallPolicy   string   `json:"recall_policy,omitempty"`
	OccurredAt     string   `json:"occurred_at,omitempty"`
	DueAt          string   `json:"due_at,omitempty"`
	Status         string   `json:"status,omitempty"`
	AffectResolved *bool    `json:"affect_resolved,omitempty"`
	ResolutionNote string   `json:"resolution_note,omitempty"`
}

type updateInput struct {
	ID             string   `json:"id"`
	Mode           string   `json:"mode,omitempty"`
	Body           *string  `json:"body,omitempty"`
	Title          *string  `json:"title,omitempty"`
	Tags           []string `json:"tags,omitempty"`
	Triggers       []string `json:"triggers,omitempty"`
	RecallPolicy   *string  `json:"recall_policy,omitempty"`
	Status         *string  `json:"status,omitempty"`
	DueAt          *string  `json:"due_at,omitempty"`
	AffectResolved *bool    `json:"affect_resolved,omitempty"`
	ResolutionNote *string  `json:"resolution_note,omitempty"`
}

type forgetInput struct {
	ID         string `json:"id"`
	HardDelete bool   `json:"hard_delete,omitempty"`
}

func requirePrincipal(ctx context.Context) (model.Principal, error) {
	principal, ok := policy.PrincipalFromContext(ctx)
	if !ok || principal.Character == "" {
		return model.Principal{}, model.ErrUnauthorized
	}
	return principal, nil
}

func parseTime(raw string) (*time.Time, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	parsed, err := time.Parse(time.RFC3339, trimmed)
	if err != nil {
		return nil, model.ErrInvalidInput
	}
	return &parsed, nil
}

func jsonResult(value any) (*mcp.CallToolResult, any, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, nil, toolErr(err)
	}
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: string(data)}},
	}, nil, nil
}

var errInternalTool = errors.New("internal error")

func toolErr(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, model.ErrSoulReadOnly):
		return model.ErrSoulReadOnly
	case errors.Is(err, model.ErrCrossWriteForbidden):
		return model.ErrCrossWriteForbidden
	case errors.Is(err, model.ErrForbidden):
		return model.ErrForbidden
	case errors.Is(err, model.ErrNotFound):
		return model.ErrNotFound
	case errors.Is(err, model.ErrConflict):
		return model.ErrConflict
	case errors.Is(err, model.ErrInvalidCategory):
		return model.ErrInvalidCategory
	case errors.Is(err, model.ErrInvalidFrontmatter):
		return model.ErrInvalidFrontmatter
	case errors.Is(err, model.ErrInvalidInput):
		return model.ErrInvalidInput
	case errors.Is(err, model.ErrPathEscape):
		return model.ErrPathEscape
	case errors.Is(err, model.ErrUnauthorized):
		return model.ErrUnauthorized
	default:
		return errInternalTool
	}
}
