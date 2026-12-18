package index

import (
	"context"
	"database/sql"
	"time"

	"github.com/yw0nam/yui-memory/internal/model"
)

type IndexedBodyRow struct {
	Summary model.NoteSummary
	Body    string
}

type BacklinkSource struct {
	Ref          model.NoteRef
	RecallPolicy model.RecallPolicy
}

const noteSummaryColumns = `note_id, rel_path, category, title, tags, recall_policy, status, priority, occurred_at, due_at, invalid_at, mod_time, size_bytes`

func scanNoteSummary(scanner interface{ Scan(dest ...any) error }, extra ...any) (model.NoteSummary, error) {
	var (
		noteID, relPath, category, title string
		tagsJSON, recallPolicy, status   string
		priority                         int
		occurredAt, dueAt, invalidAt     sql.NullInt64
		modMillis, sizeBytes             int64
	)
	dest := []any{
		&noteID, &relPath, &category, &title, &tagsJSON, &recallPolicy, &status, &priority,
		&occurredAt, &dueAt, &invalidAt, &modMillis, &sizeBytes,
	}
	dest = append(dest, extra...)
	if err := scanner.Scan(dest...); err != nil {
		return model.NoteSummary{}, err
	}
	if recallPolicy == "" {
		recallPolicy = string(model.RecallPolicyNormal)
	}
	return model.NoteSummary{
		ID:           noteID,
		RelPath:      relPath,
		Category:     model.Category(category),
		Title:        title,
		Tags:         unmarshalStrings(tagsJSON),
		RecallPolicy: model.RecallPolicy(recallPolicy),
		Status:       model.ProspectiveStatus(status),
		Priority:     priority,
		OccurredAt:   nullMillisToTime(occurredAt),
		DueAt:        nullMillisToTime(dueAt),
		InvalidAt:    nullMillisToTime(invalidAt),
		UpdatedAt:    time.UnixMilli(modMillis).UTC(),
		SizeBytes:    sizeBytes,
	}, nil
}

func appendBrowseFilters(query string, args []any, category model.Category, includeInvalid, includeDreams bool) (string, []any) {
	if category != "" {
		query += ` AND category = ?`
		args = append(args, string(category))
	}
	if !includeInvalid {
		query += ` AND invalid_at IS NULL`
	}
	if !includeDreams {
		query += ` AND category != 'dreams'`
	}
	return query, args
}

func (s *Store) ListNoteMeta(
	ctx context.Context,
	character string,
	category model.Category,
	status model.ProspectiveStatus,
	includeInvalid bool,
	includeDreams bool,
) ([]model.NoteSummary, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if s == nil || s.reader == nil {
		return []model.NoteSummary{}, nil
	}
	query := `SELECT ` + noteSummaryColumns + ` FROM notes WHERE character = ?`
	args := []any{character}
	if status != "" {
		query += ` AND status = ?`
		args = append(args, string(status))
	}
	query, args = appendBrowseFilters(query, args, category, includeInvalid, includeDreams)
	query += ` ORDER BY rel_path ASC`
	rows, err := s.readerQuery(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]model.NoteSummary, 0)
	for rows.Next() {
		summary, err := scanNoteSummary(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, summary)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) StreamNoteBodies(
	ctx context.Context,
	character string,
	category model.Category,
	includeInvalid bool,
	includeDreams bool,
	fn func(row IndexedBodyRow) (bool, error),
) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if s == nil || s.reader == nil {
		return nil
	}
	query := `SELECT ` + noteSummaryColumns + `, body FROM notes WHERE character = ? AND recall_policy != 'ask_first'`
	query, args := appendBrowseFilters(query, []any{character}, category, includeInvalid, includeDreams)
	query += ` ORDER BY rel_path ASC`
	rows, err := s.readerQuery(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return err
		}
		var body string
		summary, err := scanNoteSummary(rows, &body)
		if err != nil {
			return err
		}
		keepGoing, err := fn(IndexedBodyRow{Summary: summary, Body: body})
		if err != nil {
			return err
		}
		if !keepGoing {
			return nil
		}
	}
	return rows.Err()
}

func (s *Store) ListBacklinks(
	ctx context.Context,
	character string,
	dstNoteID string,
	includeDreams bool,
	limit int,
) ([]BacklinkSource, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if s == nil || s.reader == nil {
		return []BacklinkSource{}, nil
	}
	query := `SELECT n.note_id, n.rel_path, n.category, n.title, n.recall_policy
		FROM edges e
		JOIN notes n ON n.character = e.character AND n.note_id = e.src_note_id
		WHERE e.character = ? AND e.dst_note_id = ?
			AND e.src_note_id != e.dst_note_id
			AND n.invalid_at IS NULL
			AND n.recall_policy != 'ask_first'`
	args := []any{character, dstNoteID}
	if !includeDreams {
		query += ` AND n.category != 'dreams'`
	}
	query += ` ORDER BY n.mod_time DESC, n.note_id ASC`
	if limit > 0 {
		query += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := s.readerQuery(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]BacklinkSource, 0)
	for rows.Next() {
		var ref model.NoteRef
		var category, recallPolicy string
		if err := rows.Scan(&ref.ID, &ref.RelPath, &category, &ref.Title, &recallPolicy); err != nil {
			return nil, err
		}
		ref.Category = model.Category(category)
		if recallPolicy == "" {
			recallPolicy = string(model.RecallPolicyNormal)
		}
		out = append(out, BacklinkSource{Ref: ref, RecallPolicy: model.RecallPolicy(recallPolicy)})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
