package mcpapi

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/yw0nam/yui-memory/internal/model"
)

type listInput struct {
	Category       string `json:"category,omitempty" jsonschema:"One category: core, episodic, semantic, procedural, prospective or dreams. Default: all but dreams."`
	Glob           string `json:"glob,omitempty" jsonschema:"Path pattern such as episodic/2026/**. A pattern without a slash matches the file name."`
	Status         string `json:"status,omitempty" jsonschema:"Only notes with this status: open, completed, cancelled or snoozed."`
	IncludeInvalid bool   `json:"include_invalid,omitempty" jsonschema:"true to include superseded and forgotten notes."`
	Scope          string `json:"scope,omitempty" jsonschema:"private (default), or group to leave out scoped and ask_first notes."`
	Sort           string `json:"sort,omitempty" jsonschema:"updated_desc (default), path_asc or occurred_desc."`
	Limit          int    `json:"limit,omitempty" jsonschema:"Notes per page. Default 50, at most 100."`
	Cursor         string `json:"cursor,omitempty" jsonschema:"next_cursor from the previous page. Keep the same sort."`
}

type grepInput struct {
	Query          string `json:"query" jsonschema:"The text to find, or a pattern when regex is true."`
	Regex          bool   `json:"regex,omitempty" jsonschema:"true to treat query as an RE2 regular expression."`
	CaseSensitive  bool   `json:"case_sensitive,omitempty" jsonschema:"Default false."`
	Category       string `json:"category,omitempty" jsonschema:"One category: core, episodic, semantic, procedural, prospective or dreams. Default: all but dreams."`
	Glob           string `json:"glob,omitempty" jsonschema:"Path pattern such as episodic/2026/**. A pattern without a slash matches the file name."`
	IncludeInvalid bool   `json:"include_invalid,omitempty" jsonschema:"true to include superseded and forgotten notes."`
	Scope          string `json:"scope,omitempty" jsonschema:"private (default), or group to leave out scoped notes. ask_first notes are never searched."`
	ContextLines   int    `json:"context_lines,omitempty" jsonschema:"Lines to show around each match, 0 to 3. Default 0."`
	MaxMatches     int    `json:"max_matches,omitempty" jsonschema:"Default 20, at most 100."`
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
