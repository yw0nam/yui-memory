package index

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/yw0nam/yui-memory/internal/model"
	"github.com/yw0nam/yui-memory/internal/policy"
)

func (s *Store) Rebuild(ctx context.Context, character string, notes []model.Note) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(character) == "" {
		return fmt.Errorf("%w: character is required", model.ErrInvalidInput)
	}
	prepared, err := prepareRebuildNotes(character, notes)
	if err != nil {
		return err
	}
	vecReady := s.vecReady.Load() && s.opts.Embedder != nil
	vecs := s.embedRebuildNotes(ctx, prepared, vecReady)
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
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
	vecExists, err := tableExists(ctx, tx, "notes_vec")
	if err != nil {
		return err
	}
	oldIDs, err := collectCharacterNoteIDs(ctx, tx, character)
	if err != nil {
		return err
	}
	if err := clearCharacterIndexTx(ctx, tx, character, oldIDs, vecExists); err != nil {
		return err
	}
	if err := insertRebuildNotesTx(ctx, tx, prepared, vecs, vecReady && vecExists); err != nil {
		return err
	}
	if err := rebuildEdgesTx(ctx, tx, character); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	committed = true
	s.invalidateGraph(character)
	return nil
}

func prepareRebuildNotes(character string, notes []model.Note) ([]model.Note, error) {
	prepared := make([]model.Note, 0, len(notes))
	seenIDs := make(map[string]struct{}, len(notes))
	seenRelPaths := make(map[string]struct{}, len(notes))
	for i := range notes {
		note := notes[i]
		note.Character = character
		normalizeNote(&note, character)
		if note.RelPath == "" {
			return nil, fmt.Errorf("%w: note rel_path is required", model.ErrInvalidInput)
		}
		if _, dup := seenIDs[note.Frontmatter.ID]; dup {
			continue
		}
		if _, dup := seenRelPaths[note.RelPath]; dup {
			continue
		}
		seenIDs[note.Frontmatter.ID] = struct{}{}
		seenRelPaths[note.RelPath] = struct{}{}
		prepared = append(prepared, note)
	}
	return prepared, nil
}

func (s *Store) embedRebuildNotes(ctx context.Context, notes []model.Note, vecReady bool) [][]float32 {
	vecs := make([][]float32, len(notes))
	if !vecReady || s.opts.Embedder == nil {
		return vecs
	}
	dim := s.opts.Embedder.Dim()
	for i := range notes {
		if notes[i].Frontmatter.InvalidAt != nil || notes[i].Category == model.CategoryDreams ||
			policy.IsSoulPath(notes[i].RelPath) {
			continue
		}
		raw, err := s.opts.Embedder.Embed(ctx, noteEmbedText(notes[i]))
		if err != nil {
			continue
		}
		if v, ok := l2Normalize(raw); ok && len(v) == dim {
			vecs[i] = v
		}
	}
	return vecs
}

func collectCharacterNoteIDs(ctx context.Context, tx *sql.Tx, character string) ([]int64, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM notes WHERE character = ?`, character)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return ids, nil
}

func clearCharacterIndexTx(ctx context.Context, tx *sql.Tx, character string, oldIDs []int64, vecExists bool) error {
	for _, id := range oldIDs {
		if _, err := tx.ExecContext(ctx, `DELETE FROM notes_fts WHERE rowid = ?`, id); err != nil {
			return err
		}
		if vecExists {
			if _, err := tx.ExecContext(ctx, `DELETE FROM notes_vec WHERE note_id = ?`, id); err != nil {
				return err
			}
		}
	}
	for _, statement := range []string{
		`DELETE FROM triggers WHERE character = ?`,
		`DELETE FROM file_state WHERE character = ?`,
		`DELETE FROM edges WHERE character = ?`,
		`DELETE FROM notes WHERE character = ?`,
	} {
		if _, err := tx.ExecContext(ctx, statement, character); err != nil {
			return err
		}
	}
	return nil
}

func insertRebuildNotesTx(ctx context.Context, tx *sql.Tx, notes []model.Note, vecs [][]float32, insertVec bool) error {
	for i := range notes {
		if _, err := insertNoteTx(ctx, tx, notes[i], vecs[i], insertVec); err != nil {
			return err
		}
	}
	return nil
}

type edgeNode struct {
	id      string
	relPath string
	links   []model.Wikilink
}

func rebuildEdgesTx(ctx context.Context, tx *sql.Tx, character string) error {
	nodes, err := loadEdgeNodes(ctx, tx, character)
	if err != nil {
		return err
	}
	relMap, baseMap := buildEdgeMaps(nodes)
	if _, err := tx.ExecContext(ctx, `DELETE FROM edges WHERE character = ?`, character); err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO edges(character, src_note_id, dst_note_id) VALUES (?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, node := range nodes {
		if err := insertNodeEdges(ctx, stmt, character, node, relMap, baseMap); err != nil {
			return err
		}
	}
	return nil
}

func loadEdgeNodes(ctx context.Context, tx *sql.Tx, character string) ([]edgeNode, error) {
	rows, err := tx.QueryContext(ctx, `SELECT note_id, rel_path, wikilinks FROM notes WHERE character = ? AND invalid_at IS NULL AND category != 'dreams' ORDER BY id`, character)
	if err != nil {
		return nil, err
	}
	var nodes []edgeNode
	for rows.Next() {
		var id, relPath, linksJSON string
		if err := rows.Scan(&id, &relPath, &linksJSON); err != nil {
			_ = rows.Close()
			return nil, err
		}
		nodes = append(nodes, edgeNode{id: id, relPath: relPath, links: unmarshalWikilinks(linksJSON)})
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return nodes, nil
}

func buildEdgeMaps(nodes []edgeNode) (relMap, baseMap map[string]string) {
	relMap = make(map[string]string, len(nodes))
	baseMap = make(map[string]string, len(nodes))
	for _, node := range nodes {
		relNoExt := strings.TrimSuffix(pathClean(node.relPath), ".md")
		if relNoExt != "" {
			relMap[relNoExt] = node.id
		}
		base := relNoExt
		if slash := strings.LastIndexByte(base, '/'); slash >= 0 {
			base = base[slash+1:]
		}
		addUniqueLink(baseMap, base, node.id)
		if len(base) > 11 && base[4] == '-' && base[7] == '-' && base[10] == '_' {
			addUniqueLink(baseMap, base[11:], node.id)
		}
	}
	return relMap, baseMap
}

func addUniqueLink(m map[string]string, key, id string) {
	if key == "" {
		return
	}
	if existing, ok := m[key]; ok {
		if existing != id {
			m[key] = ""
		}
		return
	}
	m[key] = id
}

func insertNodeEdges(ctx context.Context, stmt *sql.Stmt, character string, node edgeNode, relMap, baseMap map[string]string) error {
	for _, wikilink := range node.links {
		target := normalizeLinkTarget(wikilink.Target)
		if target == "" {
			continue
		}
		dst := resolveEdgeTarget(target, relMap, baseMap)
		if dst == "" || dst == node.id {
			continue
		}
		if _, err := stmt.ExecContext(ctx, character, node.id, dst); err != nil {
			return err
		}
	}
	return nil
}

func resolveEdgeTarget(target string, relMap, baseMap map[string]string) string {
	if resolved, ok := relMap[target]; ok && resolved != "" {
		return resolved
	}
	if strings.Contains(target, "/") {
		return ""
	}
	if resolved, ok := baseMap[target]; ok && resolved != "" {
		return resolved
	}
	return ""
}

func (s *Store) startVectorRebuild() {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.rebuildVectors()
	}()
}

func (s *Store) rebuildVectors() {
	if s.opts.Embedder == nil {
		return
	}
	ctx := s.ctx
	dim := s.opts.Embedder.Dim()
	if dim <= 0 {
		return
	}
	modelName := s.opts.Embedder.Model()
	vectors := make(map[vectorEmbedKey][]float32)
	for attempt := 0; attempt < 6; attempt++ {
		targets, err := s.loadVectorTargets(ctx)
		if err != nil {
			return
		}
		if !embedMissingVectors(ctx, s.opts.Embedder, dim, targets, vectors) {
			return
		}
		s.writeMu.Lock()
		if ctx.Err() != nil {
			s.writeMu.Unlock()
			return
		}
		current, err := s.loadVectorTargets(ctx)
		if err != nil {
			s.writeMu.Unlock()
			return
		}
		if !allTargetsEmbedded(current, vectors) {
			s.writeMu.Unlock()
			continue
		}
		_ = s.commitVectorRebuild(ctx, current, vectors, dim, modelName)
		s.writeMu.Unlock()
		return
	}
}
