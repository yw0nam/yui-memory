package mcpapi

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/yw0nam/yui-memory/internal/model"
)

type listInput struct {
	Category       string `json:"category,omitempty"`
	Glob           string `json:"glob,omitempty"`
	Status         string `json:"status,omitempty"`
	IncludeInvalid bool   `json:"include_invalid,omitempty"`
	Scope          string `json:"scope,omitempty"`
	Sort           string `json:"sort,omitempty"`
	Limit          int    `json:"limit,omitempty"`
	Cursor         string `json:"cursor,omitempty"`
}

type grepInput struct {
	Query          string `json:"query"`
	Regex          bool   `json:"regex,omitempty"`
	CaseSensitive  bool   `json:"case_sensitive,omitempty"`
	Category       string `json:"category,omitempty"`
	Glob           string `json:"glob,omitempty"`
	IncludeInvalid bool   `json:"include_invalid,omitempty"`
	Scope          string `json:"scope,omitempty"`
	ContextLines   int    `json:"context_lines,omitempty"`
	MaxMatches     int    `json:"max_matches,omitempty"`
}

func (t *tools) list(ctx context.Context, _ *mcp.CallToolRequest, in listInput) (*mcp.CallToolResult, any, error) {
	principal, err := requirePrincipal(ctx)
	if err != nil {
		return nil, nil, toolErr(err)
	}
	resp, err := t.svc.ListNotes(ctx, principal, model.ListNotesQuery{
		Category:       model.Category(in.Category),
		Glob:           in.Glob,
		Status:         model.ProspectiveStatus(in.Status),
		IncludeInvalid: in.IncludeInvalid,
		Scope:          model.Scope(in.Scope),
		Sort:           model.ListSort(in.Sort),
		Limit:          in.Limit,
		Cursor:         in.Cursor,
	})
	if err != nil {
		return nil, nil, toolErr(err)
	}
	return jsonResult(resp)
}

func (t *tools) grep(ctx context.Context, _ *mcp.CallToolRequest, in grepInput) (*mcp.CallToolResult, any, error) {
	principal, err := requirePrincipal(ctx)
	if err != nil {
		return nil, nil, toolErr(err)
	}
	resp, err := t.svc.GrepNotes(ctx, principal, model.GrepQuery{
		Query:          in.Query,
		Regex:          in.Regex,
		CaseSensitive:  in.CaseSensitive,
		Category:       model.Category(in.Category),
		Glob:           in.Glob,
		IncludeInvalid: in.IncludeInvalid,
		Scope:          model.Scope(in.Scope),
		ContextLines:   in.ContextLines,
		MaxMatches:     in.MaxMatches,
	})
	if err != nil {
		return nil, nil, toolErr(err)
	}
	return jsonResult(resp)
}
