package httpapi

import (
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/yw0nam/yui-memory/internal/model"
)

func mustCreateBrowseNote(t *testing.T, env *testEnv, payload string) model.NoteView {
	t.Helper()
	status, body := doRaw(t, http.MethodPost, env.url+"/v1/notes", testAPIKey, payload)
	if status != http.StatusCreated {
		t.Fatalf("POST /v1/notes status = %d body=%s, want 201", status, body)
	}
	return decodeBody[model.NoteView](t, body)
}

func seedBrowseNotes(t *testing.T, env *testEnv) map[string]model.NoteView {
	t.Helper()
	return map[string]model.NoteView{
		"alpha": mustCreateBrowseNote(t, env,
			`{"category":"semantic","slug":"alpha","title":"Alpha","body":"line one\nalpha needle here\nline three\nregex 42 value\nline five","occurred_at":"2025-01-01T00:00:00Z"}`),
		"beta": mustCreateBrowseNote(t, env,
			`{"category":"episodic","slug":"beta","title":"Beta","body":"beta body","occurred_at":"2025-06-01T00:00:00Z"}`),
		"gamma": mustCreateBrowseNote(t, env,
			`{"category":"procedural","slug":"gamma","title":"Gamma","body":"gamma scoped token","recall_policy":"scoped_implicit"}`),
		"quiet": mustCreateBrowseNote(t, env,
			`{"category":"semantic","slug":"quiet","title":"Quiet","body":"quiet needle secret","recall_policy":"ask_first"}`),
		"dream": mustCreateBrowseNote(t, env,
			`{"category":"dreams","slug":"dream-one","title":"Dream One","body":"dream needle text"}`),
		"todo": mustCreateBrowseNote(t, env,
			`{"category":"prospective","slug":"todo","title":"Todo","body":"todo body","status":"open"}`),
	}
}

func listRelPaths(items []model.NoteSummary) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		out = append(out, item.RelPath)
	}
	return out
}

func TestBrowseListNotesEndpoint(t *testing.T) {
	env := newTestEnv(t, nil)
	seedBrowseNotes(t, env)

	status, body := doRaw(t, http.MethodGet, env.url+"/v1/notes?sort=path_asc", testAPIKey, "")
	if status != http.StatusOK {
		t.Fatalf("GET /v1/notes status = %d body=%s, want 200", status, body)
	}
	listed := decodeBody[model.ListNotesResponse](t, body)
	wantAll := []string{
		"episodic/2025/06/2025-06-01_beta.md",
		"procedural/gamma.md",
		"prospective/todo.md",
		"semantic/alpha.md",
		"semantic/quiet.md",
	}
	if listed.Total != len(wantAll) || !reflect.DeepEqual(listRelPaths(listed.Items), wantAll) {
		t.Errorf("path_asc list total=%d items=%v, want total=%d %v",
			listed.Total, listRelPaths(listed.Items), len(wantAll), wantAll)
	}
	if listed.NextCursor != "" {
		t.Errorf("unpaged next_cursor = %q, want empty", listed.NextCursor)
	}

	status, body = doRaw(t, http.MethodGet, env.url+"/v1/notes?category=episodic", testAPIKey, "")
	if status != http.StatusOK {
		t.Fatalf("category filter status = %d body=%s", status, body)
	}
	if got := listRelPaths(decodeBody[model.ListNotesResponse](t, body).Items); !reflect.DeepEqual(got, wantAll[:1]) {
		t.Errorf("category=episodic items = %v, want %v", got, wantAll[:1])
	}

	status, body = doRaw(t, http.MethodGet, env.url+"/v1/notes?status=open", testAPIKey, "")
	if status != http.StatusOK {
		t.Fatalf("status filter status = %d body=%s", status, body)
	}
	if got := listRelPaths(decodeBody[model.ListNotesResponse](t, body).Items); !reflect.DeepEqual(got, []string{"prospective/todo.md"}) {
		t.Errorf("status=open items = %v, want prospective/todo.md", got)
	}

	status, body = doRaw(t, http.MethodGet, env.url+"/v1/notes?glob="+url.QueryEscape("semantic/*")+"&sort=path_asc", testAPIKey, "")
	if status != http.StatusOK {
		t.Fatalf("glob filter status = %d body=%s", status, body)
	}
	if got := listRelPaths(decodeBody[model.ListNotesResponse](t, body).Items); !reflect.DeepEqual(got, []string{"semantic/alpha.md", "semantic/quiet.md"}) {
		t.Errorf("glob=semantic/* items = %v, want semantic alpha + quiet", got)
	}

	status, body = doRaw(t, http.MethodGet, env.url+"/v1/notes?scope=group&sort=path_asc", testAPIKey, "")
	if status != http.StatusOK {
		t.Fatalf("scope=group status = %d body=%s", status, body)
	}
	wantGroup := []string{"episodic/2025/06/2025-06-01_beta.md", "prospective/todo.md", "semantic/alpha.md"}
	if got := listRelPaths(decodeBody[model.ListNotesResponse](t, body).Items); !reflect.DeepEqual(got, wantGroup) {
		t.Errorf("scope=group items = %v, want %v", got, wantGroup)
	}

	status, body = doRaw(t, http.MethodGet, env.url+"/v1/notes?category=dreams", testAPIKey, "")
	if status != http.StatusOK {
		t.Fatalf("category=dreams status = %d body=%s", status, body)
	}
	if got := listRelPaths(decodeBody[model.ListNotesResponse](t, body).Items); !reflect.DeepEqual(got, []string{"dreams/dream-one.md"}) {
		t.Errorf("category=dreams items = %v, want dreams/dream-one.md", got)
	}

	status, body = doRaw(t, http.MethodGet, env.url+"/v1/notes?glob="+url.QueryEscape("dreams/*"), testAPIKey, "")
	if status != http.StatusOK {
		t.Fatalf("glob=dreams/* status = %d body=%s", status, body)
	}
	if got := listRelPaths(decodeBody[model.ListNotesResponse](t, body).Items); !reflect.DeepEqual(got, []string{"dreams/dream-one.md"}) {
		t.Errorf("glob=dreams/* items = %v, want dreams/dream-one.md", got)
	}

	status, body = doRaw(t, http.MethodGet, env.url+"/v1/notes?sort=occurred_desc", testAPIKey, "")
	if status != http.StatusOK {
		t.Fatalf("occurred_desc status = %d body=%s", status, body)
	}
	occurred := decodeBody[model.ListNotesResponse](t, body).Items
	if len(occurred) != len(wantAll) || occurred[0].RelPath != "episodic/2025/06/2025-06-01_beta.md" || occurred[1].RelPath != "semantic/alpha.md" {
		t.Errorf("occurred_desc first items = %v, want beta then alpha", listRelPaths(occurred))
	}

	// Walk all pages with limit=2 and verify cursor pagination is stable.
	var paged []string
	cursor := ""
	for page := 0; page < 5; page++ {
		target := env.url + "/v1/notes?sort=path_asc&limit=2"
		if cursor != "" {
			target += "&cursor=" + url.QueryEscape(cursor)
		}
		status, body = doRaw(t, http.MethodGet, target, testAPIKey, "")
		if status != http.StatusOK {
			t.Fatalf("paged GET status = %d body=%s", status, body)
		}
		resp := decodeBody[model.ListNotesResponse](t, body)
		paged = append(paged, listRelPaths(resp.Items)...)
		if resp.Total != len(wantAll) {
			t.Errorf("paged total = %d, want %d", resp.Total, len(wantAll))
		}
		if resp.NextCursor == "" {
			break
		}
		cursor = resp.NextCursor
	}
	if !reflect.DeepEqual(paged, wantAll) {
		t.Errorf("paged items = %v, want %v", paged, wantAll)
	}

	for _, tc := range []struct {
		query string
	}{
		{"character=bob"},
		{"character="},
		{"limit=abc"},
		{"include_invalid=maybe"},
		{"sort=bogus"},
		{"cursor=not-base64!"},
		{"scope=bogus"},
	} {
		status, body = doRaw(t, http.MethodGet, env.url+"/v1/notes?"+tc.query, testAPIKey, "")
		if status != http.StatusBadRequest {
			t.Errorf("GET /v1/notes?%s status = %d body=%s, want 400", tc.query, status, body)
			continue
		}
		if envl := decodeBody[testErrorEnvelope](t, body); envl.Error.Code != "invalid_input" {
			t.Errorf("GET /v1/notes?%s code = %q, want invalid_input", tc.query, envl.Error.Code)
		}
	}
}

func TestBrowseGrepEndpoint(t *testing.T) {
	env := newTestEnv(t, nil)
	seedBrowseNotes(t, env)

	status, body := doRaw(t, http.MethodPost, env.url+"/v1/grep", testAPIKey, `{"query":"alpha needle"}`)
	if status != http.StatusOK {
		t.Fatalf("POST /v1/grep literal status = %d body=%s, want 200", status, body)
	}
	literal := decodeBody[model.GrepResponse](t, body)
	if len(literal.Matches) != 1 {
		t.Fatalf("literal matches = %+v, want 1", literal.Matches)
	}
	match := literal.Matches[0]
	if match.RelPath != "semantic/alpha.md" || match.Line != 2 || match.Text != "alpha needle here" {
		t.Errorf("literal match = %+v, want semantic/alpha.md line 2", match)
	}

	status, body = doRaw(t, http.MethodPost, env.url+"/v1/grep", testAPIKey, `{"query":"regex \\d+","regex":true}`)
	if status != http.StatusOK {
		t.Fatalf("POST /v1/grep regex status = %d body=%s, want 200", status, body)
	}
	regex := decodeBody[model.GrepResponse](t, body)
	if len(regex.Matches) != 1 || regex.Matches[0].Line != 4 || regex.Matches[0].Text != "regex 42 value" {
		t.Errorf("regex matches = %+v, want line 4 regex 42 value", regex.Matches)
	}

	// ask_first notes are skipped completely, and dreams are excluded by default.
	status, body = doRaw(t, http.MethodPost, env.url+"/v1/grep", testAPIKey, `{"query":"quiet needle"}`)
	if status != http.StatusOK {
		t.Fatalf("grep ask_first status = %d body=%s", status, body)
	}
	if got := decodeBody[model.GrepResponse](t, body); len(got.Matches) != 0 {
		t.Errorf("ask_first grep matches = %+v, want none", got.Matches)
	}
	status, body = doRaw(t, http.MethodPost, env.url+"/v1/grep", testAPIKey, `{"query":"needle"}`)
	if status != http.StatusOK {
		t.Fatalf("grep needle status = %d body=%s", status, body)
	}
	if got := decodeBody[model.GrepResponse](t, body); len(got.Matches) != 1 || got.Matches[0].RelPath != "semantic/alpha.md" {
		t.Errorf("grep needle matches = %+v, want only semantic/alpha.md", got.Matches)
	}

	// Grep line numbers map 1:1 onto by-path line reads.
	pathURL := env.url + "/v1/notes/by-path?path=" + url.QueryEscape(match.RelPath)
	lineURL := pathURL + "&start_line=" + strconv.Itoa(match.Line) + "&end_line=" + strconv.Itoa(match.Line)
	status, body = doRaw(t, http.MethodGet, lineURL, testAPIKey, "")
	if status != http.StatusOK {
		t.Fatalf("by-path line read status = %d body=%s, want 200", status, body)
	}
	view := decodeBody[model.NoteView](t, body)
	if view.Body != match.Text {
		t.Errorf("by-path line body = %q, want grep text %q", view.Body, match.Text)
	}

	for _, tc := range []struct {
		name string
		body string
	}{
		{"unknown field", `{"query":"needle","character":"bob"}`},
		{"empty query", `{"query":""}`},
		{"invalid regex", `{"query":"[","regex":true}`},
	} {
		status, body = doRaw(t, http.MethodPost, env.url+"/v1/grep", testAPIKey, tc.body)
		if status != http.StatusBadRequest {
			t.Errorf("grep %s status = %d body=%s, want 400", tc.name, status, body)
			continue
		}
		if envl := decodeBody[testErrorEnvelope](t, body); envl.Error.Code != "invalid_input" {
			t.Errorf("grep %s code = %q, want invalid_input", tc.name, envl.Error.Code)
		}
	}
}

func TestBrowseReadByPathEndpoint(t *testing.T) {
	env := newTestEnv(t, nil)
	notes := seedBrowseNotes(t, env)
	mustCreateBrowseNote(t, env,
		`{"category":"semantic","slug":"source","title":"Source","body":"See [[semantic/alpha]] for details"}`)

	status, body := doRaw(t, http.MethodGet,
		env.url+"/v1/notes/by-path?path="+url.QueryEscape("semantic/alpha.md"), testAPIKey, "")
	if status != http.StatusOK {
		t.Fatalf("GET by-path status = %d body=%s, want 200", status, body)
	}
	view := decodeBody[model.NoteView](t, body)
	if view.ID != notes["alpha"].ID || view.RelPath != "semantic/alpha.md" || view.Body != notes["alpha"].Body {
		t.Errorf("by-path view = %+v, want alpha note", view)
	}
	if len(view.Backlinks) != 1 || view.Backlinks[0].RelPath != "semantic/source.md" {
		t.Errorf("by-path backlinks = %+v, want semantic/source.md", view.Backlinks)
	}

	status, body = doRaw(t, http.MethodGet,
		env.url+"/v1/notes/by-path?path="+url.QueryEscape("semantic/alpha.md")+"&start_line=2&end_line=2", testAPIKey, "")
	if status != http.StatusOK {
		t.Fatalf("by-path line range status = %d body=%s, want 200", status, body)
	}
	ranged := decodeBody[model.NoteView](t, body)
	if ranged.Body != "alpha needle here" || ranged.StartLine != 2 || ranged.EndLine != 2 || ranged.TotalLines != 5 || !ranged.Truncated {
		t.Errorf("by-path line range = %+v, want line 2 of 5 truncated", ranged)
	}

	// Literal route wins over {id}; missing path yields 400, not a 404 id lookup.
	status, body = doRaw(t, http.MethodGet, env.url+"/v1/notes/by-path", testAPIKey, "")
	if status != http.StatusBadRequest {
		t.Errorf("by-path missing path status = %d body=%s, want 400", status, body)
	}
	status, body = doRaw(t, http.MethodGet, env.url+"/v1/notes/by-path?path="+url.QueryEscape("   "), testAPIKey, "")
	if status != http.StatusBadRequest {
		t.Errorf("by-path blank path status = %d body=%s, want 400", status, body)
	}

	// A ULID is not accepted on the path route (no id fallback).
	status, body = doRaw(t, http.MethodGet,
		env.url+"/v1/notes/by-path?path="+url.QueryEscape(notes["alpha"].ID), testAPIKey, "")
	if status != http.StatusBadRequest && status != http.StatusNotFound {
		t.Errorf("by-path ULID status = %d body=%s, want 400 or 404", status, body)
	}

	// Path traversal is rejected.
	status, body = doRaw(t, http.MethodGet,
		env.url+"/v1/notes/by-path?path="+url.QueryEscape("../../etc/passwd"), testAPIKey, "")
	if status != http.StatusBadRequest && status != http.StatusForbidden {
		t.Errorf("by-path traversal status = %d body=%s, want 400 or 403", status, body)
	}

	status, body = doRaw(t, http.MethodGet,
		env.url+"/v1/notes/by-path?path="+url.QueryEscape("semantic/alpha.md")+"&start_line=abc", testAPIKey, "")
	if status != http.StatusBadRequest {
		t.Errorf("by-path start_line=abc status = %d body=%s, want 400", status, body)
	}
	if envl := decodeBody[testErrorEnvelope](t, body); envl.Error.Code != "invalid_input" {
		t.Errorf("by-path start_line=abc code = %q, want invalid_input", envl.Error.Code)
	}
}

func TestBrowseGetNoteByIDLinesAndBacklinks(t *testing.T) {
	env := newTestEnv(t, nil)
	notes := seedBrowseNotes(t, env)
	mustCreateBrowseNote(t, env,
		`{"category":"semantic","slug":"source","title":"Source","body":"See [[semantic/alpha]] for details"}`)

	status, body := doRaw(t, http.MethodGet,
		env.url+"/v1/notes/"+notes["alpha"].ID+"?start_line=2&end_line=3", testAPIKey, "")
	if status != http.StatusOK {
		t.Fatalf("GET note lines status = %d body=%s, want 200", status, body)
	}
	view := decodeBody[model.NoteView](t, body)
	if view.Body != "alpha needle here\nline three" || view.StartLine != 2 || view.EndLine != 3 || view.TotalLines != 5 || !view.Truncated {
		t.Errorf("GET note lines = %+v, want lines 2-3 of 5 truncated", view)
	}
	if len(view.Backlinks) != 1 || view.Backlinks[0].RelPath != "semantic/source.md" {
		t.Errorf("GET note backlinks = %+v, want semantic/source.md", view.Backlinks)
	}

	// Empty line params mean no slicing.
	status, body = doRaw(t, http.MethodGet,
		env.url+"/v1/notes/"+notes["alpha"].ID+"?start_line=&end_line=", testAPIKey, "")
	if status != http.StatusOK {
		t.Fatalf("GET note empty lines status = %d body=%s, want 200", status, body)
	}
	full := decodeBody[model.NoteView](t, body)
	if full.Body != notes["alpha"].Body || full.StartLine != 0 || full.EndLine != 0 {
		t.Errorf("GET note empty lines = %+v, want full body unsliced", full)
	}

	for _, param := range []string{"start_line=abc", "end_line=abc"} {
		status, body = doRaw(t, http.MethodGet, env.url+"/v1/notes/"+notes["alpha"].ID+"?"+param, testAPIKey, "")
		if status != http.StatusBadRequest {
			t.Errorf("GET note %s status = %d body=%s, want 400", param, status, body)
			continue
		}
		if envl := decodeBody[testErrorEnvelope](t, body); envl.Error.Code != "invalid_input" {
			t.Errorf("GET note %s code = %q, want invalid_input", param, envl.Error.Code)
		}
	}
}

func TestBrowseHTTPPolicyGlobSoftDeleteAndCursorContract(t *testing.T) {
	env := newTestEnv(t, nil)
	notes := seedBrowseNotes(t, env)
	mustCreateBrowseNote(t, env,
		`{"category":"semantic","slug":"explicit-only","title":"Explicit Only","body":"explicit secret","recall_policy":"scoped_explicit"}`)
	stale := mustCreateBrowseNote(t, env,
		`{"category":"semantic","slug":"stale-item","title":"Stale","body":"stale needle text"}`)
	if status, body := doRaw(t, http.MethodDelete, env.url+"/v1/notes/"+stale.ID, testAPIKey, ""); status != http.StatusOK {
		t.Fatalf("DELETE stale status = %d body=%s, want 200", status, body)
	}

	// Basename glob (*alpha*) and recursive glob (**/*.md) both exclude dreams and soft-deleted notes.
	status, body := doRaw(t, http.MethodGet, env.url+"/v1/notes?glob="+url.QueryEscape("*alpha*"), testAPIKey, "")
	if status != http.StatusOK {
		t.Fatalf("basename glob status = %d body=%s", status, body)
	}
	if got := listRelPaths(decodeBody[model.ListNotesResponse](t, body).Items); !reflect.DeepEqual(got, []string{"semantic/alpha.md"}) {
		t.Errorf("glob=*alpha* = %v, want [semantic/alpha.md]", got)
	}
	status, body = doRaw(t, http.MethodGet, env.url+"/v1/notes?glob="+url.QueryEscape("**/*.md")+"&sort=path_asc", testAPIKey, "")
	if status != http.StatusOK {
		t.Fatalf("recursive glob status = %d body=%s", status, body)
	}
	for _, p := range listRelPaths(decodeBody[model.ListNotesResponse](t, body).Items) {
		if p == "dreams/dream-one.md" || p == "semantic/stale-item.md" {
			t.Errorf("glob=**/*.md leaked %q", p)
		}
	}
	if status, _ = doRaw(t, http.MethodGet, env.url+"/v1/notes?glob="+url.QueryEscape("[bad"), testAPIKey, ""); status != http.StatusBadRequest {
		t.Errorf("invalid glob status = %d, want 400", status)
	}

	// scope=group hides scoped_implicit, scoped_explicit, and ask_first in both list and grep.
	status, body = doRaw(t, http.MethodGet, env.url+"/v1/notes?scope=group&sort=path_asc", testAPIKey, "")
	if status != http.StatusOK {
		t.Fatalf("group list status = %d body=%s", status, body)
	}
	for _, p := range listRelPaths(decodeBody[model.ListNotesResponse](t, body).Items) {
		if p == "procedural/gamma.md" || p == "semantic/explicit-only.md" || p == "semantic/quiet.md" {
			t.Errorf("group list leaked %q", p)
		}
	}
	status, body = doRaw(t, http.MethodPost, env.url+"/v1/grep", testAPIKey, `{"query":"explicit secret","scope":"group"}`)
	if status != http.StatusOK || len(decodeBody[model.GrepResponse](t, body).Matches) != 0 {
		t.Errorf("group grep leaked scoped_explicit: status=%d body=%s", status, body)
	}

	// include_invalid=true reveals soft-deleted note in both list and grep.
	status, body = doRaw(t, http.MethodGet, env.url+"/v1/notes?glob="+url.QueryEscape("*stale*")+"&include_invalid=true", testAPIKey, "")
	if status != http.StatusOK || !reflect.DeepEqual(listRelPaths(decodeBody[model.ListNotesResponse](t, body).Items), []string{"semantic/stale-item.md"}) {
		t.Errorf("include_invalid list = %d %s", status, body)
	}
	status, body = doRaw(t, http.MethodPost, env.url+"/v1/grep", testAPIKey, `{"query":"stale needle","include_invalid":true}`)
	if status != http.StatusOK || len(decodeBody[model.GrepResponse](t, body).Matches) != 1 {
		t.Errorf("include_invalid grep = %d %s", status, body)
	}

	// Opaque cursor obtained under one sort is rejected when replayed under a different sort.
	status, body = doRaw(t, http.MethodGet, env.url+"/v1/notes?sort=path_asc&limit=2", testAPIKey, "")
	if status != http.StatusOK {
		t.Fatalf("page1 status = %d body=%s", status, body)
	}
	opaqueCursor := decodeBody[model.ListNotesResponse](t, body).NextCursor
	if opaqueCursor == "" {
		t.Fatal("expected non-empty next_cursor")
	}
	status, body = doRaw(t, http.MethodGet, env.url+"/v1/notes?sort=updated_desc&cursor="+url.QueryEscape(opaqueCursor), testAPIKey, "")
	if status != http.StatusBadRequest || decodeBody[testErrorEnvelope](t, body).Error.Code != "invalid_input" {
		t.Errorf("cursor sort mismatch = %d %s, want 400 invalid_input", status, body)
	}

	// Grep case sensitivity, context lines, dreams opt-in, CJK UTF-8 truncation, and max_matches cap.
	status, body = doRaw(t, http.MethodPost, env.url+"/v1/grep", testAPIKey, `{"query":"ALPHA","case_sensitive":true}`)
	if status != http.StatusOK || len(decodeBody[model.GrepResponse](t, body).Matches) != 0 {
		t.Errorf("case_sensitive grep = %d %s, want 0 matches", status, body)
	}
	status, body = doRaw(t, http.MethodPost, env.url+"/v1/grep", testAPIKey, `{"query":"alpha needle","context_lines":1}`)
	if status != http.StatusOK {
		t.Fatalf("context grep status = %d body=%s", status, body)
	}
	ctxResp := decodeBody[model.GrepResponse](t, body)
	if len(ctxResp.Matches) != 1 || !reflect.DeepEqual(ctxResp.Matches[0].Before, []string{"line one"}) || !reflect.DeepEqual(ctxResp.Matches[0].After, []string{"line three"}) {
		t.Errorf("context grep matches = %+v", ctxResp.Matches)
	}
	status, body = doRaw(t, http.MethodPost, env.url+"/v1/grep", testAPIKey, `{"query":"dream needle","category":"dreams"}`)
	if status != http.StatusOK || len(decodeBody[model.GrepResponse](t, body).Matches) != 1 {
		t.Errorf("dreams opt-in grep = %d %s, want 1 match", status, body)
	}
	longCJK := strings.Repeat("가나다라마바사", 40) + "찾을단어" + strings.Repeat("아자차카타파하", 40)
	mustCreateBrowseNote(t, env, `{"category":"semantic","slug":"cjk-long","title":"CJK","body":"`+longCJK+`\n찾을단어 두번째"}`)
	status, body = doRaw(t, http.MethodPost, env.url+"/v1/grep", testAPIKey, `{"query":"찾을단어","max_matches":1}`)
	if status != http.StatusOK {
		t.Fatalf("cjk grep status = %d body=%s", status, body)
	}
	cjkResp := decodeBody[model.GrepResponse](t, body)
	if len(cjkResp.Matches) != 1 || !cjkResp.Truncated || !utf8.ValidString(cjkResp.Matches[0].Text) || !strings.Contains(cjkResp.Matches[0].Text, "찾을단어") {
		t.Errorf("cjk truncated grep = %+v", cjkResp)
	}

	// ask_first read gating, ask_first backlink exclusion, cross-read backlink omission, and line-range edges.
	mustCreateBrowseNote(t, env, `{"category":"semantic","slug":"ask-linker","title":"Ask Linker","body":"links [[semantic/alpha]]","recall_policy":"ask_first"}`)
	status, body = doRaw(t, http.MethodGet, env.url+"/v1/notes/by-path?path="+url.QueryEscape("semantic/alpha.md"), testAPIKey, "")
	if status != http.StatusOK || len(decodeBody[model.NoteView](t, body).Backlinks) != 0 {
		t.Errorf("ask_first backlink leaked: status=%d body=%s", status, body)
	}
	status, body = doRaw(t, http.MethodGet, env.url+"/v1/notes/by-path?path="+url.QueryEscape("semantic/quiet.md"), testAPIKey, "")
	if status != http.StatusOK || decodeBody[model.NoteView](t, body).Body != "" {
		t.Errorf("unconfirmed ask_first leaked body: %d %s", status, body)
	}
	status, body = doRaw(t, http.MethodGet, env.url+"/v1/notes/by-path?path="+url.QueryEscape("semantic/quiet.md")+"&confirm=true", testAPIKey, "")
	if status != http.StatusOK || decodeBody[model.NoteView](t, body).Body != notes["quiet"].Body {
		t.Errorf("confirmed ask_first = %d %s", status, body)
	}
	status, body = doRaw(t, http.MethodGet, env.url+"/v1/notes/by-path?path="+url.QueryEscape("semantic/alpha.md")+"&start_line=99", testAPIKey, "")
	if status != http.StatusOK || decodeBody[model.NoteView](t, body).Body != "" || decodeBody[model.NoteView](t, body).TotalLines != 5 {
		t.Errorf("start_line past EOF = %d %s", status, body)
	}
	status, _ = doRaw(t, http.MethodGet, env.url+"/v1/notes/by-path?path="+url.QueryEscape("semantic/alpha.md")+"&start_line=4&end_line=2", testAPIKey, "")
	if status != http.StatusBadRequest {
		t.Errorf("end_line < start_line status = %d, want 400", status)
	}

	// Cross-character read by path allows shared normal note without backlinks and blocks ask_first.
	if st, b := doRaw(t, http.MethodPost, env.url+"/v1/notes", bobAPIKey, `{"category":"semantic","slug":"bob-shared","title":"Bob Shared","body":"hello from bob","tags":["shared"]}`); st != http.StatusCreated {
		t.Fatalf("bob create shared = %d %s", st, b)
	}
	if st, b := doRaw(t, http.MethodPost, env.url+"/v1/notes", bobAPIKey, `{"category":"semantic","slug":"bob-linker","title":"Bob Linker","body":"[[semantic/bob-shared]]"}`); st != http.StatusCreated {
		t.Fatalf("bob create linker = %d %s", st, b)
	}
	if st, b := doRaw(t, http.MethodPost, env.url+"/v1/notes", bobAPIKey, `{"category":"semantic","slug":"bob-ask","title":"Bob Ask","body":"secret","tags":["shared"],"recall_policy":"ask_first"}`); st != http.StatusCreated {
		t.Fatalf("bob create ask = %d %s", st, b)
	}
	status, body = doRaw(t, http.MethodGet, env.url+"/v1/notes/by-path?character=bob&path="+url.QueryEscape("semantic/bob-shared.md"), testAPIKey, "")
	if status != http.StatusOK {
		t.Fatalf("cross by-path status = %d body=%s", status, body)
	}
	crossView := decodeBody[model.NoteView](t, body)
	if crossView.Body != "hello from bob" || len(crossView.Backlinks) != 0 {
		t.Errorf("cross by-path view = %+v, want body without backlinks", crossView)
	}
	status, _ = doRaw(t, http.MethodGet, env.url+"/v1/notes/by-path?character=bob&path="+url.QueryEscape("semantic/bob-ask.md"), testAPIKey, "")
	if status != http.StatusForbidden {
		t.Errorf("cross by-path ask_first status = %d, want 403", status)
	}
}
