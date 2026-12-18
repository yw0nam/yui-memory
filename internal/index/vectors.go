package index

import (
	"context"
	"database/sql"
	"strconv"

	"github.com/yw0nam/yui-memory/internal/policy"
)

type vectorEmbedKey struct {
	character   string
	relPath     string
	contentHash string
}

type vectorTarget struct {
	id       int64
	key      noteKey
	embedKey vectorEmbedKey
	text     string
}

func (s *Store) loadVectorTargets(ctx context.Context) ([]vectorTarget, error) {
	rows, err := s.writer.QueryContext(ctx,
		`SELECT id, character, note_id, rel_path, content_hash, title, body FROM notes WHERE invalid_at IS NULL AND category != 'dreams' ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []vectorTarget
	for rows.Next() {
		var item vectorTarget
		var title, body string
		if err := rows.Scan(&item.id, &item.key.character, &item.key.id, &item.embedKey.relPath, &item.embedKey.contentHash, &title, &body); err != nil {
			return nil, err
		}
		if policy.IsSoulPath(item.embedKey.relPath) {
			continue
		}
		item.embedKey.character = item.key.character
		item.text = title + "\n" + body
		out = append(out, item)
	}
	return out, rows.Err()
}

func embedMissingVectors(ctx context.Context, embedder Embedder, dim int, targets []vectorTarget, vectors map[vectorEmbedKey][]float32) bool {
	for _, item := range targets {
		if _, ok := vectors[item.embedKey]; ok {
			continue
		}
		if ctx.Err() != nil {
			return false
		}
		raw, err := embedder.Embed(ctx, item.text)
		if err != nil {
			return false
		}
		vec, ok := l2Normalize(raw)
		if !ok || len(vec) != dim {
			return false
		}
		vectors[item.embedKey] = vec
	}
	return true
}

func allTargetsEmbedded(targets []vectorTarget, vectors map[vectorEmbedKey][]float32) bool {
	for _, item := range targets {
		if _, ok := vectors[item.embedKey]; !ok {
			return false
		}
	}
	return true
}

func (s *Store) commitVectorRebuild(ctx context.Context, current []vectorTarget, vectors map[vectorEmbedKey][]float32, dim int, modelName string) error {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	if err := writeVectorIndex(ctx, tx, current, vectors, dim, modelName); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	committed = true
	s.vecReady.Store(true)
	return nil
}

func writeVectorIndex(ctx context.Context, tx *sql.Tx, current []vectorTarget, vectors map[vectorEmbedKey][]float32, dim int, modelName string) error {
	if _, err := tx.ExecContext(ctx, `DROP TABLE IF EXISTS notes_vec`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, createVecTableSQL(dim)); err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO notes_vec(note_id, character, embedding) VALUES(?, ?, ?)`)
	if err != nil {
		return err
	}
	if err := insertVectorRows(ctx, stmt, current, vectors); err != nil {
		_ = stmt.Close()
		return err
	}
	if err := stmt.Close(); err != nil {
		return err
	}
	if err := setMeta(ctx, tx, "embed_model", modelName); err != nil {
		return err
	}
	if err := setMeta(ctx, tx, "embed_dim", strconv.Itoa(dim)); err != nil {
		return err
	}
	return setMeta(ctx, tx, "vec_schema", vecSchemaPartitioned)
}

func insertVectorRows(ctx context.Context, stmt *sql.Stmt, current []vectorTarget, vectors map[vectorEmbedKey][]float32) error {
	for _, item := range current {
		vec := vectors[item.embedKey]
		if len(vec) == 0 {
			continue
		}
		if _, err := stmt.ExecContext(ctx, item.id, item.key.character, encodeVector(vec)); err != nil {
			return err
		}
	}
	return nil
}
