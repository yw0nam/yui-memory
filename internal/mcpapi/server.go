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
		Description: "Recall what long-term memory holds about a subject, best match first. Use it before answering from memory, and before memory_write to find a note that already holds the subject.",
	}, handlers.recall)
	mcp.AddTool[listInput, any](server, &mcp.Tool{
		Name:        "memory_list",
		Description: "Browse notes by category, path or status, such as every open promise. Returns paths and metadata; memory_read gives the text.",
	}, handlers.list)
	mcp.AddTool[grepInput, any](server, &mcp.Tool{
		Name:        "memory_grep",
		Description: "Find exact words in the text of notes, such as a name or a quoted promise. Returns paths and line numbers for memory_read. To search by meaning, use memory_recall.",
	}, handlers.grep)
	mcp.AddTool[readInput, any](server, &mcp.Tool{
		Name:        "memory_read",
		Description: "Read one note in full, with the notes that link to it. Pass exactly one of id or path, taken from a recall, list or grep result.",
	}, handlers.read)
	mcp.AddTool[writeInput, any](server, &mcp.Tool{
		Name:        "memory_write",
		Description: "Save one new memory as its own note. Recall the subject first. When a known fact has changed, pass the old note's id in supersedes, and the old note stays as history. When the fact is the same and only its wording or status changes, use memory_update. The memory is saved once the result has an id.",
	}, handlers.write)
	mcp.AddTool[updateInput, any](server, &mcp.Tool{
		Name:        "memory_update",
		Description: "Edit a note in place: better wording, or a new status when a promise is kept or cancelled. The previous text is lost, so when the fact itself changed, use memory_write with supersedes.",
	}, handlers.update)
	mcp.AddTool[forgetInput, any](server, &mcp.Tool{
		Name:        "memory_forget",
		Description: "Take a memory that was never true out of recall; its file stays. When a fact has changed, use memory_write with supersedes.",
	}, handlers.forget)
}

type recallInput struct {
	Query            string   `json:"query" jsonschema:"The subject in natural language, with the names and words the note would use."`
	Scope            string   `json:"scope,omitempty" jsonschema:"private when you talk with the user alone, group when others are present. When omitted, notes with a scoped recall_policy stay hidden."`
	Explicit         bool     `json:"explicit,omitempty" jsonschema:"true when the user asks about the subject directly. With scope private, this also finds scoped_explicit notes."`
	IncludeCrossRead bool     `json:"include_cross_read,omitempty" jsonschema:"true to add notes that other characters share with you."`
	MaxTokens        int      `json:"max_tokens,omitempty" jsonschema:"Token budget for the returned notes. Default 1200."`
	Categories       []string `json:"categories,omitempty" jsonschema:"Only these categories: core, episodic, semantic, procedural, prospective. Default: all of them."`
	ConfirmAskFirst  []string `json:"confirm_ask_first,omitempty" jsonschema:"Ids of redacted results to open. Ask the user first and pass the ids they agreed to."`
}

type readInput struct {
	ID        string `json:"id,omitempty" jsonschema:"Note id."`
	Path      string `json:"path,omitempty" jsonschema:"Note path, such as semantic/user.md."`
	StartLine int    `json:"start_line,omitempty" jsonschema:"First line to return, counted from 1."`
	EndLine   int    `json:"end_line,omitempty" jsonschema:"Last line to return, inclusive. Default: 400 lines from start_line."`
	Confirm   bool   `json:"confirm,omitempty" jsonschema:"true once the user agrees to open an ask_first note. Until then its text comes back empty."`
	Character string `json:"character,omitempty" jsonschema:"Another character who shares notes with you. Default: your own notes."`
}

type writeInput struct {
	Category       string   `json:"category" jsonschema:"episodic: a dated moment. semantic: a lasting fact, preference, person or relationship. procedural: a rule, routine or way to comfort. prospective: a promise, anniversary or follow-up."`
	Slug           string   `json:"slug,omitempty" jsonschema:"File name. Leave it out to name the file after the title; a slug already in use returns a conflict."`
	Title          string   `json:"title" jsonschema:"Short title that names the subject."`
	Body           string   `json:"body" jsonschema:"One fact in one to three sentences that stand alone: names, absolute dates, in the language you speak with the user."`
	Tags           []string `json:"tags,omitempty" jsonschema:"Labels for the note."`
	Triggers       []string `json:"triggers,omitempty" jsonschema:"For procedural and prospective notes: words that bring the note up when a message contains one."`
	Supersedes     []string `json:"supersedes,omitempty" jsonschema:"Ids of the notes this one replaces."`
	RecallPolicy   string   `json:"recall_policy,omitempty" jsonschema:"normal (default); scoped_implicit: private talk only; scoped_explicit: private talk, and only when asked about directly; ask_first: the text stays hidden until the user agrees."`
	OccurredAt     string   `json:"occurred_at,omitempty" jsonschema:"For episodic notes: when it happened. RFC 3339 with an offset, such as 2026-01-31T21:00:00+09:00."`
	DueAt          string   `json:"due_at,omitempty" jsonschema:"For prospective notes: when it is due. RFC 3339 with an offset, such as 2026-01-31T21:00:00+09:00."`
	Status         string   `json:"status,omitempty" jsonschema:"For prospective notes: open (default), completed, cancelled or snoozed."`
	AffectResolved *bool    `json:"affect_resolved,omitempty" jsonschema:"For episodic notes: whether the feelings of the moment are settled."`
	ResolutionNote string   `json:"resolution_note,omitempty" jsonschema:"How those feelings were settled."`
}

type updateInput struct {
	ID             string   `json:"id" jsonschema:"Note id."`
	Mode           string   `json:"mode,omitempty" jsonschema:"replace (default) puts body in place of the text; append adds body at the end."`
	Body           *string  `json:"body,omitempty" jsonschema:"New text."`
	Title          *string  `json:"title,omitempty" jsonschema:"New title."`
	Tags           []string `json:"tags,omitempty" jsonschema:"New list of tags; replaces the old list."`
	Triggers       []string `json:"triggers,omitempty" jsonschema:"New list of trigger words; replaces the old list."`
	RecallPolicy   *string  `json:"recall_policy,omitempty" jsonschema:"Omit to keep the current one. normal; scoped_implicit: private talk only; scoped_explicit: private talk, and only when asked about directly; ask_first: the text stays hidden until the user agrees."`
	Status         *string  `json:"status,omitempty" jsonschema:"open, completed, cancelled or snoozed."`
	DueAt          *string  `json:"due_at,omitempty" jsonschema:"New due time. RFC 3339 with an offset, such as 2026-01-31T21:00:00+09:00."`
	AffectResolved *bool    `json:"affect_resolved,omitempty" jsonschema:"Whether the feelings of the moment are settled."`
	ResolutionNote *string  `json:"resolution_note,omitempty" jsonschema:"How those feelings were settled."`
}

type forgetInput struct {
	ID         string `json:"id" jsonschema:"Note id."`
	HardDelete bool   `json:"hard_delete,omitempty" jsonschema:"true erases the file for good. Set it only when the user asks to erase the memory."`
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
