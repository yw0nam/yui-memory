package mcpapi

import (
	"context"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/yw0nam/yui-memory/internal/model"
	"github.com/yw0nam/yui-memory/internal/service"
	"github.com/yw0nam/yui-memory/internal/vault"
)

type tools struct {
	svc *service.Service
}

func (t *tools) recall(ctx context.Context, _ *mcp.CallToolRequest, in recallInput) (*mcp.CallToolResult, any, error) {
	principal, err := requirePrincipal(ctx)
	if err != nil {
		return nil, nil, toolErr(err)
	}
	categories := make([]model.Category, len(in.Categories))
	for i, category := range in.Categories {
		categories[i] = model.Category(category)
	}
	resp, err := t.svc.Recall(ctx, principal, model.RecallQuery{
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
}

func (t *tools) read(ctx context.Context, _ *mcp.CallToolRequest, in readInput) (*mcp.CallToolResult, any, error) {
	principal, err := requirePrincipal(ctx)
	if err != nil {
		return nil, nil, toolErr(err)
	}
	hasID := strings.TrimSpace(in.ID) != ""
	hasPath := strings.TrimSpace(in.Path) != ""
	if hasID == hasPath {
		return nil, nil, toolErr(model.ErrInvalidInput)
	}
	ref := in.ID
	if hasPath {
		ref = in.Path
	}
	view, err := t.svc.ReadNoteView(ctx, principal, ref, model.ReadNoteOptions{
		Character: in.Character,
		Confirm:   in.Confirm,
		StartLine: in.StartLine,
		EndLine:   in.EndLine,
		PathOnly:  hasPath,
	})
	if err != nil {
		return nil, nil, toolErr(err)
	}
	return jsonResult(view)
}

func (t *tools) write(ctx context.Context, _ *mcp.CallToolRequest, in writeInput) (*mcp.CallToolResult, any, error) {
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
	note, err := t.svc.CreateNote(ctx, principal, vault.CreateNoteRequest{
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
}

func (t *tools) update(ctx context.Context, _ *mcp.CallToolRequest, in updateInput) (*mcp.CallToolResult, any, error) {
	principal, err := requirePrincipal(ctx)
	if err != nil {
		return nil, nil, toolErr(err)
	}
	patch, err := buildUpdatePatch(in)
	if err != nil {
		return nil, nil, toolErr(err)
	}
	note, err := t.svc.UpdateNote(ctx, principal, in.ID, patch)
	if err != nil {
		return nil, nil, toolErr(err)
	}
	return jsonResult(note.View())
}

func buildUpdatePatch(in updateInput) (vault.UpdateNoteRequest, error) {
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
			return vault.UpdateNoteRequest{}, err
		}
		patch.DueAt = dueAt
	}
	return patch, nil
}

func (t *tools) forget(ctx context.Context, _ *mcp.CallToolRequest, in forgetInput) (*mcp.CallToolResult, any, error) {
	principal, err := requirePrincipal(ctx)
	if err != nil {
		return nil, nil, toolErr(err)
	}
	result, err := t.svc.DeleteNote(ctx, principal, in.ID, in.HardDelete)
	if err != nil {
		return nil, nil, toolErr(err)
	}
	return jsonResult(result)
}
