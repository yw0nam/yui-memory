package index

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/yw0nam/yui-memory/internal/model"
	"github.com/yw0nam/yui-memory/internal/policy"
)

func normalizeNote(note *model.Note, character string) {
	if note.Character == "" {
		note.Character = character
	}
	note.RelPath = cleanRelPath(note.RelPath)
	if note.Category == "" {
		if slash := strings.IndexByte(note.RelPath, '/'); slash > 0 {
			note.Category = model.Category(note.RelPath[:slash])
		}
	}
	if note.Frontmatter.ID == "" && note.RelPath != "" {
		note.Frontmatter.ID = "path:" + note.RelPath
	}
	if note.Frontmatter.RecallPolicy == "" {
		note.Frontmatter.RecallPolicy = model.RecallPolicyNormal
	}
}

func noteEmbedText(note model.Note) string {
	return note.Frontmatter.Title + "\n" + note.Body
}

type oldNoteRow struct {
	id      int64
	noteID  string
	relPath string
}

func findOldNotesTx(ctx context.Context, tx *sql.Tx, character, relPath, noteID string) ([]oldNoteRow, error) {
	query := `SELECT id, note_id, rel_path FROM notes WHERE character = ? AND rel_path = ?`
	args := []any{character, relPath}
	if noteID != "" {
		query = `SELECT id, note_id, rel_path FROM notes WHERE character = ? AND (rel_path = ? OR note_id = ?)`
		args = append(args, noteID)
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var old []oldNoteRow
	for rows.Next() {
		var row oldNoteRow
		if err := rows.Scan(&row.id, &row.noteID, &row.relPath); err != nil {
			return nil, err
		}
		old = append(old, row)
	}
	return old, rows.Err()
}

func deleteNoteRowsTx(ctx context.Context, tx *sql.Tx, character string, old []oldNoteRow, deleteVec bool) error {
	for _, row := range old {
		if _, err := tx.ExecContext(ctx, `DELETE FROM notes_fts WHERE rowid = ?`, row.id); err != nil {
			return err
		}
		if deleteVec {
			if _, err := tx.ExecContext(ctx, `DELETE FROM notes_vec WHERE note_id = ?`, row.id); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM triggers WHERE character = ? AND note_id = ?`, character, row.noteID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM file_state WHERE character = ? AND rel_path = ?`, character, row.relPath); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM notes WHERE id = ?`, row.id); err != nil {
			return err
		}
	}
	return nil
}

func insertNoteTx(ctx context.Context, tx *sql.Tx, note model.Note, vec []float32, insertVec bool) (int64, error) {
	tagsJSON := marshalStrings(note.Frontmatter.Tags)
	triggersJSON := marshalStrings(note.Frontmatter.Triggers)
	linksJSON := marshalWikilinks(note.Wikilinks)
	var modMillis int64
	if !note.ModTime.IsZero() {
		modMillis = note.ModTime.UTC().UnixMilli()
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO notes(
		character, note_id, rel_path, category, title, body, tags, triggers, wikilinks,
		recall_policy, invalid_at, occurred_at, due_at, status, priority, content_hash, mod_time, size_bytes
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		note.Character, note.Frontmatter.ID, note.RelPath, string(note.Category),
		note.Frontmatter.Title, note.Body, tagsJSON, triggersJSON, linksJSON,
		string(note.Frontmatter.RecallPolicy), timeToMillis(note.Frontmatter.InvalidAt),
		timeToMillis(note.Frontmatter.OccurredAt), timeToMillis(note.Frontmatter.DueAt),
		string(note.Frontmatter.Status), note.Frontmatter.Priority, note.ContentHash,
		modMillis, note.SizeBytes)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	isSoul := policy.IsSoulPath(note.RelPath)
	if !isSoul {
		if _, err := tx.ExecContext(ctx, `INSERT INTO notes_fts(rowid, title, tags, triggers, body) VALUES (?, ?, ?, ?, ?)`,
			id, note.Frontmatter.Title, strings.Join(note.Frontmatter.Tags, " "),
			strings.Join(note.Frontmatter.Triggers, " "), note.Body); err != nil {
			return 0, err
		}
		for _, trigger := range note.Frontmatter.Triggers {
			if strings.TrimSpace(trigger) == "" {
				continue
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO triggers(character, note_id, pattern) VALUES (?, ?, ?)`,
				note.Character, note.Frontmatter.ID, trigger); err != nil {
				return 0, err
			}
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO file_state(character, rel_path, content_hash, mod_time, size_bytes) VALUES (?, ?, ?, ?, ?)`,
		note.Character, note.RelPath, note.ContentHash, modMillis, note.SizeBytes); err != nil {
		return 0, err
	}
	if insertVec && len(vec) > 0 && !isSoul {
		if _, err := tx.ExecContext(ctx, `INSERT INTO notes_vec(note_id, character, embedding) VALUES (?, ?, ?)`, id, note.Character, encodeVector(vec)); err != nil {
			return 0, err
		}
	}
	return id, nil
}

func (s *Store) embedUpsertNote(ctx context.Context, note model.Note, vecReady bool) []float32 {
	if !vecReady || s.opts.Embedder == nil || policy.IsSoulPath(note.RelPath) ||
		note.Frontmatter.InvalidAt != nil || note.Category == model.CategoryDreams {
		return nil
	}
	raw, err := s.opts.Embedder.Embed(ctx, noteEmbedText(note))
	if err != nil {
		return nil
	}
	if v, ok := l2Normalize(raw); ok && len(v) == s.opts.Embedder.Dim() {
		return v
	}
	return nil
}

func applyDeleteTx(ctx context.Context, tx *sql.Tx, character string, old []oldNoteRow, vecExists, hardDelete bool) error {
	if hardDelete {
		if err := deleteNoteRowsTx(ctx, tx, character, old, vecExists); err != nil {
			return err
		}
		return rebuildEdgesTx(ctx, tx, character)
	}
	nowMillis := time.Now().UTC().UnixMilli()
	for _, row := range old {
		if _, err := tx.ExecContext(ctx, `UPDATE notes SET invalid_at = ? WHERE id = ?`, nowMillis, row.id); err != nil {
			return err
		}
		if vecExists {
			if _, err := tx.ExecContext(ctx, `DELETE FROM notes_vec WHERE note_id = ?`, row.id); err != nil {
				return err
			}
		}
	}
	return rebuildEdgesTx(ctx, tx, character)
}
