package mcpapi

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/yw0nam/yui-memory/internal/model"
)

func TestListBrowseToolsExactSevenAndSchemas(t *testing.T) {
	env := newMCPTestEnv(t)
	session := connectSession(t, env.url, aliceKey)
	result, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	names := make([]string, 0, len(result.Tools))
	for _, tool := range result.Tools {
		names = append(names, tool.Name)
	}
	sort.Strings(names)
	wantNames := []string{
		"memory_forget", "memory_grep", "memory_list",
		"memory_read", "memory_recall", "memory_update", "memory_write",
	}
	if strings.Join(names, ",") != strings.Join(wantNames, ",") {
		t.Fatalf("tools = %v, want %v", names, wantNames)
	}
	requiredByTool := map[string][]string{}
	for _, tool := range result.Tools {
		schema, ok := tool.InputSchema.(map[string]any)
		if !ok {
			t.Fatalf("%s InputSchema type = %T, want map", tool.Name, tool.InputSchema)
		}
		rawReq, _ := schema["required"].([]any)
		for _, item := range rawReq {
			if name, ok := item.(string); ok {
				requiredByTool[tool.Name] = append(requiredByTool[tool.Name], name)
			}
		}
	}
	if got := requiredByTool["memory_read"]; len(got) != 0 {
		t.Errorf("memory_read required = %v, want none", got)
	}
	for _, name := range []string{"memory_list", "memory_grep"} {
		found := false
		for _, field := range requiredByTool[name] {
			if field == "query" {
				found = true
			}
		}
		if name == "memory_grep" && !found {
			t.Errorf("memory_grep required = %v, want query", requiredByTool[name])
		}
		if name == "memory_list" && len(requiredByTool[name]) != 0 {
			t.Errorf("memory_list required = %v, want none", requiredByTool[name])
		}
	}
}

func TestMCPListNotesBrowseAndCursor(t *testing.T) {
	env := newMCPTestEnv(t)
	session := connectSession(t, env.url, aliceKey)
	writeToolNote(t, session, map[string]any{
		"category": "semantic",
		"slug":     "tea",
		"title":    "Tea",
		"body":     "bodysecret canary tea\nsecond line",
		"tags":     []string{"drink"},
	})
	writeToolNote(t, session, map[string]any{
		"category": "semantic",
		"slug":     "coffee",
		"title":    "Coffee",
		"body":     "bodysecret canary coffee",
	})
	writeToolNote(t, session, map[string]any{
		"category": "episodic",
		"slug":     "journal",
		"title":    "Journal",
		"body":     "bodysecret canary journal",
	})

	firstRes := callTool(t, session, "memory_list", map[string]any{
		"category": "semantic",
		"glob":     "semantic/*.md",
		"scope":    "private",
		"sort":     "path_asc",
		"limit":    1,
	})
	if strings.Contains(toolErrorText(t, firstRes), "bodysecret") {
		t.Errorf("memory_list leaked body content: %q", toolErrorText(t, firstRes))
	}
	first := decodeToolJSON[model.ListNotesResponse](t, firstRes)
	if first.Total != 2 || len(first.Items) != 1 {
		t.Fatalf("first page = %+v, want total 2 with 1 item", first)
	}
	if first.Items[0].RelPath != "semantic/coffee.md" || first.Items[0].Title != "Coffee" {
		t.Errorf("first item = %+v, want semantic/coffee.md Coffee", first.Items[0])
	}
	if first.NextCursor == "" {
		t.Fatal("first next_cursor empty, want cursor for second page")
	}
	second := decodeToolJSON[model.ListNotesResponse](t, callTool(t, session, "memory_list", map[string]any{
		"category": "semantic",
		"glob":     "semantic/*.md",
		"scope":    "private",
		"sort":     "path_asc",
		"limit":    1,
		"cursor":   first.NextCursor,
	}))
	if len(second.Items) != 1 || second.Items[0].RelPath != "semantic/tea.md" {
		t.Errorf("second page = %+v, want semantic/tea.md", second)
	}
	if second.NextCursor != "" {
		t.Errorf("second next_cursor = %q, want empty", second.NextCursor)
	}
	if strings.Join(second.Items[0].Tags, ",") != "drink" {
		t.Errorf("second item tags = %v, want drink", second.Items[0].Tags)
	}
}

func TestMCPGrepLineParityWithRead(t *testing.T) {
	env := newMCPTestEnv(t)
	session := connectSession(t, env.url, aliceKey)
	writeToolNote(t, session, map[string]any{
		"category": "semantic",
		"slug":     "scan",
		"title":    "Scan",
		"body":     "alpha line\ntarget needle here\ngamma line\nsecond needle line\n",
	})
	writeToolNote(t, session, map[string]any{
		"category": "semantic",
		"slug":     "other",
		"title":    "Other",
		"body":     "unrelated body",
	})

	literal := decodeToolJSON[model.GrepResponse](t, callTool(t, session, "memory_grep", map[string]any{
		"query": "needle",
	}))
	if len(literal.Matches) != 2 {
		t.Fatalf("literal matches = %+v, want 2", literal.Matches)
	}
	if literal.Matches[0].RelPath != "semantic/scan.md" || literal.Matches[0].Line != 2 ||
		literal.Matches[1].Line != 4 {
		t.Errorf("literal match locations = %+v, want scan.md lines 2 and 4", literal.Matches)
	}
	for _, match := range literal.Matches {
		view := decodeToolJSON[model.NoteView](t, callTool(t, session, "memory_read", map[string]any{
			"path":       match.RelPath,
			"start_line": match.Line,
			"end_line":   match.Line,
		}))
		if view.Body != match.Text {
			t.Errorf("read line %d = %q, grep text = %q", match.Line, view.Body, match.Text)
		}
		if view.StartLine != match.Line || view.EndLine != match.Line || view.TotalLines != 4 {
			t.Errorf("read line metadata = start:%d end:%d total:%d, want %d/%d/4",
				view.StartLine, view.EndLine, view.TotalLines, match.Line, match.Line)
		}
	}

	regexRes := decodeToolJSON[model.GrepResponse](t, callTool(t, session, "memory_grep", map[string]any{
		"query":          `t.rget\s+needle`,
		"regex":          true,
		"case_sensitive": true,
	}))
	if len(regexRes.Matches) != 1 || regexRes.Matches[0].Line != 2 {
		t.Errorf("regex matches = %+v, want one match at line 2", regexRes.Matches)
	}
	upperSensitive := decodeToolJSON[model.GrepResponse](t, callTool(t, session, "memory_grep", map[string]any{
		"query":          "NEEDLE",
		"case_sensitive": true,
	}))
	if len(upperSensitive.Matches) != 0 {
		t.Errorf("case-sensitive uppercase matches = %+v, want none", upperSensitive.Matches)
	}
}

func TestMCPReadByIDByPathRangeAndBacklinks(t *testing.T) {
	env := newMCPTestEnv(t)
	session := connectSession(t, env.url, aliceKey)
	target := writeToolNote(t, session, map[string]any{
		"category": "semantic",
		"slug":     "target",
		"title":    "Target",
		"body":     "line one\nshared needle line\nline three",
	})
	source := writeToolNote(t, session, map[string]any{
		"category": "semantic",
		"slug":     "source",
		"title":    "Source",
		"body":     "links to [[semantic/target]]\nsecond source line",
	})

	byID := decodeToolJSON[model.NoteView](t, callTool(t, session, "memory_read", map[string]any{
		"id": target.ID,
	}))
	if byID.Character != "alice" || byID.RelPath != "semantic/target.md" {
		t.Errorf("memory_read by id = %+v, want alice semantic/target.md", byID)
	}
	if byID.Body != "line one\nshared needle line\nline three" {
		t.Errorf("memory_read by id body = %q", byID.Body)
	}
	if len(byID.Backlinks) != 1 || byID.Backlinks[0].ID != source.ID ||
		byID.Backlinks[0].RelPath != "semantic/source.md" || byID.Backlinks[0].Title != "Source" {
		t.Errorf("memory_read by id backlinks = %+v, want source", byID.Backlinks)
	}

	byPath := decodeToolJSON[model.NoteView](t, callTool(t, session, "memory_read", map[string]any{
		"path":       "semantic/target.md",
		"start_line": 2,
		"end_line":   2,
	}))
	if byPath.Body != "shared needle line" || byPath.StartLine != 2 || byPath.EndLine != 2 ||
		byPath.TotalLines != 3 || !byPath.Truncated {
		t.Errorf("memory_read by path range = %+v, want line 2 of 3 truncated", byPath)
	}
	if len(byPath.Backlinks) != 1 || byPath.Backlinks[0].ID != source.ID {
		t.Errorf("memory_read by path backlinks = %+v, want source", byPath.Backlinks)
	}

	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{name: "neither id nor path", args: map[string]any{}},
		{name: "both id and path", args: map[string]any{
			"id":   target.ID,
			"path": "semantic/target.md",
		}},
	} {
		res := callTool(t, session, "memory_read", tc.args)
		if !res.IsError || !strings.Contains(toolErrorText(t, res), "invalid input") {
			t.Errorf("%s memory_read IsError=%v text=%q, want invalid input error",
				tc.name, res.IsError, toolErrorText(t, res))
		}
	}
}

func writeToolNote(t *testing.T, session *mcp.ClientSession, args map[string]any) model.NoteView {
	t.Helper()
	return decodeToolJSON[model.NoteView](t, callTool(t, session, "memory_write", args))
}

func TestToolDescriptionsMatchGolden(t *testing.T) {
	data, err := os.ReadFile("../../integrations/testdata/tool_descriptions_golden.json")
	if err != nil {
		t.Fatalf("read golden: %v", err)
	}
	type described struct {
		Description string            `json:"description"`
		Parameters  map[string]string `json:"parameters"`
	}
	var want map[string]described
	if err := json.Unmarshal(data, &want); err != nil {
		t.Fatalf("parse golden: %v", err)
	}
	env := newMCPTestEnv(t)
	result, err := connectSession(t, env.url, aliceKey).ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	got := map[string]described{}
	for _, tool := range result.Tools {
		schema, _ := tool.InputSchema.(map[string]any)
		props, _ := schema["properties"].(map[string]any)
		params := map[string]string{}
		for name, raw := range props {
			prop, _ := raw.(map[string]any)
			params[name], _ = prop["description"].(string)
		}
		got[tool.Name] = described{Description: tool.Description, Parameters: params}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("tool descriptions = %+v, want golden %+v", got, want)
	}
}
