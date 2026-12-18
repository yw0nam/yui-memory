package service

import (
	"context"
	"strings"

	"github.com/yw0nam/yui-memory/internal/model"
	"github.com/yw0nam/yui-memory/internal/policy"
)

func (s *Service) ReadNoteView(ctx context.Context, p model.Principal, idOrPath string, opts model.ReadNoteOptions) (model.NoteView, error) {
	ctx = normalizeContext(ctx)
	if p.Character == "" {
		return model.NoteView{}, model.ErrUnauthorized
	}
	target := opts.Character
	if target == "" {
		target = p.Character
	}
	note, err := s.readViewLoadNote(ctx, p, target, idOrPath, opts)
	if err != nil {
		return model.NoteView{}, err
	}
	view := note.View()
	if err := readViewApplyLines(&view, opts.StartLine, opts.EndLine); err != nil {
		return model.NoteView{}, err
	}
	unconfirmedAskFirst := target == p.Character && effectiveRecallPolicy(note) == model.RecallPolicyAskFirst && !opts.Confirm
	if target == p.Character && !unconfirmedAskFirst {
		view.Backlinks = s.readViewBacklinks(ctx, p, note)
	}
	return view, nil
}

func (s *Service) readViewLoadNote(ctx context.Context, p model.Principal, target, idOrPath string, opts model.ReadNoteOptions) (model.Note, error) {
	if !opts.PathOnly {
		return s.ReadNote(ctx, p, idOrPath, opts.Character, opts.Confirm)
	}
	raw := strings.TrimSpace(idOrPath)
	if raw == "" {
		return model.Note{}, model.ErrInvalidInput
	}
	if target != p.Character {
		return s.readViewCrossByPath(p, target, raw)
	}
	note, err := s.vault.ReadNote(target, raw)
	if err != nil {
		return model.Note{}, err
	}
	if effectiveRecallPolicy(note) == model.RecallPolicyAskFirst && !opts.Confirm {
		note.Body = ""
		note.Wikilinks = nil
	}
	return note, nil
}

func (s *Service) readViewCrossByPath(p model.Principal, target, relPath string) (model.Note, error) {
	if _, ok := crossReadRule(p, target); !ok {
		return model.Note{}, model.ErrForbidden
	}
	note, err := s.vault.ReadNote(target, relPath)
	if err != nil {
		return model.Note{}, err
	}
	return validateCrossReadNote(p, target, note)
}

func readViewApplyLines(view *model.NoteView, startLine, endLine int) error {
	if startLine == 0 && endLine == 0 {
		view.TotalLines = len(SplitLines(view.Body))
		return nil
	}
	sliced, total, effStart, effEnd, truncated, err := SliceBodyLines(view.Body, startLine, endLine)
	if err != nil {
		return err
	}
	view.Body = sliced
	view.TotalLines = total
	view.StartLine = effStart
	view.EndLine = effEnd
	view.Truncated = truncated
	return nil
}

// readViewBacklinks is best-effort: an index lookup failure degrades to nil
// rather than failing the primary vault note read.
func (s *Service) readViewBacklinks(ctx context.Context, p model.Principal, note model.Note) []model.NoteRef {
	if s.index == nil || note.Frontmatter.ID == "" {
		return nil
	}
	includeDreams := note.Category == model.CategoryDreams
	sources, err := s.index.ListBacklinks(ctx, p.Character, note.Frontmatter.ID, includeDreams, model.MaxBacklinks)
	if err != nil {
		return nil
	}
	out := make([]model.NoteRef, 0, len(sources))
	for _, src := range sources {
		if !policy.CanIncludeBacklink(p, p.Character, src.RecallPolicy, model.ScopePrivate) {
			continue
		}
		out = append(out, src.Ref)
		if len(out) >= model.MaxBacklinks {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
