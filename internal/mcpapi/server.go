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
	"github.com/yw0nam/yui-memory/internal/vault"
)

func NewHandler(svc *service.Service) http.Handler {
	server := mcp.NewServer(&mcp.Implementation{
		Name:    "yui-memory",
		Version: "1.0.0",
	}, nil)
	registerTools(server, svc)
	return mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return server
	}, &mcp.StreamableHTTPOptions{Stateless: true})
}

func registerTools(server *mcp.Server, svc *service.Service) {
	mcp.AddTool[recallInput, any](server, &mcp.Tool{
		Name:        "memory_recall",
		Description: "Recall memories relevant to the current context.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in recallInput) (*mcp.CallToolResult, any, error) {
		principal, err := requirePrincipal(ctx)
		if err != nil {
			return nil, nil, toolErr(err)
		}
		categories := make([]model.Category, len(in.Categories))
		for i, category := range in.Categories {
			categories[i] = model.Category(category)
		}
		resp, err := svc.Recall(ctx, principal, model.RecallQuery{
			Principal:        principal,
			Query:            in.Query,
			Scope:            model.Scope(in.Scope),
			Explicit:         in.Explicit,
			IncludeCrossRead: in.IncludeCrossRead,
			MaxTokens:        in.MaxTokens,
			Categories:       categories,
			ConfirmAskFirst:  in.ConfirmAskFirst,
		})
		if err != nil {
			return nil, nil, toolErr(err)
		}
		return jsonResult(resp)
	})

	mcp.AddTool[readInput, any](server, &mcp.Tool{
		Name:        "memory_read",
		Description: "Read a single memory note by ID.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in readInput) (*mcp.CallToolResult, any, error) {
		principal, err := requirePrincipal(ctx)
		if err != nil {
			return nil, nil, toolErr(err)
		}
		note, err := svc.ReadNote(ctx, principal, in.ID, in.Character, in.Confirm)
		if err != nil {
			return nil, nil, toolErr(err)
		}
		return jsonResult(note.View())
	})

	mcp.AddTool[writeInput, any](server, &mcp.Tool{
		Name:        "memory_write",
		Description: "Write a new memory note.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in writeInput) (*mcp.CallToolResult, any, error) {
		principal, err := requirePrincipal(ctx)
		if err != nil {
			return nil, nil, toolErr(err)
		}
		occurredAt, err := parseTime(in.OccurredAt)
		if err != nil {
			return nil, nil, toolErr(err)
		}
		dueAt, err := parseTime(in.DueAt)
		if err != nil {
			return nil, nil, toolErr(err)
		}
		note, err := svc.CreateNote(ctx, principal, vault.CreateNoteRequest{
			Category:       model.Category(in.Category),
			Slug:           in.Slug,
			Title:          in.Title,
			Body:           in.Body,
			Tags:           in.Tags,
			Triggers:       in.Triggers,
			Supersedes:     in.Supersedes,
			RecallPolicy:   model.RecallPolicy(in.RecallPolicy),
			OccurredAt:     occurredAt,
			DueAt:          dueAt,
			Status:         model.ProspectiveStatus(in.Status),
			AffectResolved: in.AffectResolved,
			ResolutionNote: in.ResolutionNote,
		})
		if err != nil {
			return nil, nil, toolErr(err)
		}
		return jsonResult(note.View())
	})

	mcp.AddTool[updateInput, any](server, &mcp.Tool{
		Name:        "memory_update",
		Description: "Update an existing memory note.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in updateInput) (*mcp.CallToolResult, any, error) {
		principal, err := requirePrincipal(ctx)
		if err != nil {
			return nil, nil, toolErr(err)
		}
		patch := vault.UpdateNoteRequest{
			Mode:           in.Mode,
			Body:           in.Body,
			Title:          in.Title,
			Tags:           in.Tags,
			Triggers:       in.Triggers,
			AffectResolved: in.AffectResolved,
			ResolutionNote: in.ResolutionNote,
		}
		if in.RecallPolicy != nil {
			value := model.RecallPolicy(*in.RecallPolicy)
			patch.RecallPolicy = &value
		}
		if in.Status != nil {
			value := model.ProspectiveStatus(*in.Status)
			patch.Status = &value
		}
		if in.DueAt != nil {
			dueAt, err := parseTime(*in.DueAt)
			if err != nil {
				return nil, nil, toolErr(err)
			}
			patch.DueAt = dueAt
		}
		note, err := svc.UpdateNote(ctx, principal, in.ID, patch)
		if err != nil {
			return nil, nil, toolErr(err)
		}
		return jsonResult(note.View())
	})

	mcp.AddTool[forgetInput, any](server, &mcp.Tool{
		Name:        "memory_forget",
		Description: "Forget a memory note (soft invalidation by default).",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in forgetInput) (*mcp.CallToolResult, any, error) {
		principal, err := requirePrincipal(ctx)
		if err != nil {
			return nil, nil, toolErr(err)
		}
		result, err := svc.DeleteNote(ctx, principal, in.ID, in.HardDelete)
		if err != nil {
			return nil, nil, toolErr(err)
		}
		return jsonResult(result)
	})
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
	ID        string `json:"id"`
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
