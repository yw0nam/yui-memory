package service

import (
	"context"
	"regexp"
	"sort"

	"github.com/yw0nam/yui-memory/internal/index"
	"github.com/yw0nam/yui-memory/internal/model"
	"github.com/yw0nam/yui-memory/internal/policy"
)

type grepOptions struct {
	re           *regexp.Regexp
	scope        model.Scope
	glob         string
	contextLines int
	maxMatches   int
}

type grepState struct {
	matches       []model.GrepMatch
	scannedFiles  int
	responseBytes int
	truncated     bool
	stop          bool
}

// GrepNotes searches owner note bodies for a literal or RE2 pattern with bounded output.
func (s *Service) GrepNotes(ctx context.Context, p model.Principal, query model.GrepQuery) (model.GrepResponse, error) {
	ctx = normalizeContext(ctx)
	if p.Character == "" {
		return model.GrepResponse{}, model.ErrUnauthorized
	}
	opts, err := grepParseQuery(query)
	if err != nil {
		return model.GrepResponse{}, err
	}
	st := &grepState{matches: make([]model.GrepMatch, 0)}
	if s.index != nil {
		err = grepIndexScan(ctx, s, p, query, opts, st)
	} else {
		err = grepVaultScan(ctx, s, p, query, opts, st)
	}
	if err != nil {
		return model.GrepResponse{}, err
	}
	return model.GrepResponse{Matches: st.matches, ScannedFiles: st.scannedFiles, Truncated: st.truncated}, nil
}

func grepParseQuery(query model.GrepQuery) (grepOptions, error) {
	if query.Query == "" || len(query.Query) > model.MaxGrepQueryBytes {
		return grepOptions{}, model.ErrInvalidInput
	}
	scope, err := policy.NormalizeBrowseScope(query.Scope)
	if err != nil {
		return grepOptions{}, err
	}
	if query.Category != "" && !grepValidCategory(query.Category) {
		return grepOptions{}, model.ErrInvalidCategory
	}
	glob, err := ValidateGlob(query.Glob)
	if err != nil {
		return grepOptions{}, err
	}
	expr := query.Query
	if !query.Regex {
		expr = regexp.QuoteMeta(expr)
	}
	if !query.CaseSensitive {
		expr = "(?i:" + expr + ")"
	}
	re, err := regexp.Compile(expr)
	if err != nil {
		return grepOptions{}, model.ErrInvalidInput
	}
	return grepOptions{
		re:           re,
		scope:        scope,
		glob:         glob,
		contextLines: grepClamp(query.ContextLines, model.MaxGrepContextLines),
		maxMatches:   grepMaxMatches(query.MaxMatches),
	}, nil
}

func grepValidCategory(category model.Category) bool {
	switch category {
	case model.CategoryCore,
		model.CategoryEpisodic,
		model.CategorySemantic,
		model.CategoryProcedural,
		model.CategoryProspective,
		model.CategoryDreams:
		return true
	default:
		return false
	}
}

func grepClamp(value, upper int) int {
	if value < 0 {
		return 0
	}
	if value > upper {
		return upper
	}
	return value
}

func grepMaxMatches(value int) int {
	if value <= 0 {
		return model.DefaultGrepMaxMatches
	}
	if value > model.MaxGrepMaxMatches {
		return model.MaxGrepMaxMatches
	}
	return value
}

func grepIndexScan(ctx context.Context, s *Service, p model.Principal, query model.GrepQuery, opts grepOptions, st *grepState) error {
	includeDreams := policy.ShouldIncludeDreams(query.Category, opts.glob)
	return s.index.StreamNoteBodies(ctx, p.Character, query.Category, query.IncludeInvalid, includeDreams,
		func(row index.IndexedBodyRow) (bool, error) {
			if err := grepProcessCandidate(ctx, p, opts, st, row.Summary, row.Body); err != nil {
				return false, err
			}
			return !st.stop, nil
		})
}

func grepVaultScan(ctx context.Context, s *Service, p model.Principal, query model.GrepQuery, opts grepOptions, st *grepState) error {
	notes, err := s.vault.ListNotes(p.Character)
	if err != nil {
		return err
	}
	sort.Slice(notes, func(i, j int) bool { return notes[i].RelPath < notes[j].RelPath })
	includeDreams := policy.ShouldIncludeDreams(query.Category, opts.glob)
	for _, note := range notes {
		if !grepIncludeNote(query, includeDreams, note) {
			continue
		}
		if err := grepProcessCandidate(ctx, p, opts, st, grepSummary(note), note.Body); err != nil {
			return err
		}
		if st.stop {
			break
		}
	}
	return nil
}

func grepIncludeNote(query model.GrepQuery, includeDreams bool, note model.Note) bool {
	if query.Category != "" && note.Category != query.Category {
		return false
	}
	if !query.IncludeInvalid && note.Frontmatter.InvalidAt != nil {
		return false
	}
	return includeDreams || note.Category != model.CategoryDreams
}

func grepSummary(note model.Note) model.NoteSummary {
	return model.NoteSummary{
		ID:           note.Frontmatter.ID,
		RelPath:      note.RelPath,
		Category:     note.Category,
		Title:        note.Frontmatter.Title,
		RecallPolicy: note.Frontmatter.RecallPolicy,
		InvalidAt:    note.Frontmatter.InvalidAt,
	}
}

func grepProcessCandidate(ctx context.Context, p model.Principal, opts grepOptions, st *grepState, summary model.NoteSummary, body string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if st.stop || !policy.CanGrep(p, p.Character, summary.RecallPolicy, opts.scope) {
		return nil
	}
	matched, err := MatchGlob(opts.glob, summary.RelPath)
	if err != nil {
		return err
	}
	if !matched {
		return nil
	}
	if st.scannedFiles >= model.MaxGrepFilesScanned {
		st.truncated = true
		st.stop = true
		return nil
	}
	st.scannedFiles++
	grepScanBody(opts, st, summary, body)
	return nil
}

func grepScanBody(opts grepOptions, st *grepState, summary model.NoteSummary, body string) {
	lines := SplitLines(body)
	fileMatches := 0
	for i, line := range lines {
		loc := opts.re.FindStringIndex(line)
		if loc == nil {
			continue
		}
		if fileMatches >= model.MaxGrepMatchesPerFile {
			st.truncated = true
			return
		}
		if len(st.matches) >= opts.maxMatches {
			st.truncated = true
			st.stop = true
			return
		}
		match, added := grepBuildMatch(opts, summary, lines, i, loc)
		if st.responseBytes+added > model.MaxGrepResponseBytes && len(st.matches) > 0 {
			st.truncated = true
			st.stop = true
			return
		}
		st.responseBytes += added
		st.matches = append(st.matches, match)
		fileMatches++
	}
}

func grepBuildMatch(opts grepOptions, summary model.NoteSummary, lines []string, idx int, loc []int) (model.GrepMatch, int) {
	text := CenterMatchSnippet(lines[idx], loc[0], loc[1], model.MaxGrepMatchLineBytes)
	before := grepContextLines(lines, idx-opts.contextLines, idx)
	after := grepContextLines(lines, idx+1, idx+1+opts.contextLines)
	size := len(text)
	for _, l := range before {
		size += len(l)
	}
	for _, l := range after {
		size += len(l)
	}
	return model.GrepMatch{
		ID:       summary.ID,
		RelPath:  summary.RelPath,
		Category: summary.Category,
		Title:    summary.Title,
		Line:     idx + 1,
		Text:     text,
		Before:   before,
		After:    after,
	}, size
}

func grepContextLines(lines []string, start, end int) []string {
	if start < 0 {
		start = 0
	}
	if end > len(lines) {
		end = len(lines)
	}
	if start >= end {
		return nil
	}
	out := make([]string, 0, end-start)
	for _, line := range lines[start:end] {
		out = append(out, TruncateUTF8(line, model.MaxGrepContextLineBytes))
	}
	return out
}
