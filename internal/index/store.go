package index

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yw0nam/yui-memory/internal/model"
)

type Store struct {
	dbPath    string
	writer    *sql.DB
	reader    *sql.DB
	opts      Options
	ctx       context.Context
	cancel    context.CancelFunc
	wg        sync.WaitGroup
	closeOnce sync.Once
	closeErr  error
	writeMu   sync.Mutex
	vecReady  atomic.Bool
	closed    atomic.Bool
	stmtMu    sync.Mutex
	readStmts map[string]*sql.Stmt
	genMu     sync.Mutex
	gens      map[string]uint64
	graphMu   sync.Mutex
	graphs    map[string]*cachedGraph
	charMu    sync.RWMutex
	charCache map[string]*charCache
}

var errStoreClosed = errors.New("index: store closed")

type noteKey struct {
	character string
	id        string
}

func Open(dbPath string, opts Options) (*Store, error) {
	if isNilInterface(opts.Embedder) {
		opts.Embedder = nil
	}
	if isNilInterface(opts.Reranker) {
		opts.Reranker = nil
	}
	if strings.TrimSpace(dbPath) == "" {
		return nil, fmt.Errorf("%w: db path is required", model.ErrInvalidInput)
	}
	if dir := filepath.Dir(dbPath); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("index: create data dir: %w", err)
		}
	}
	writer, err := sql.Open("sqlite", openDSN(dbPath, false))
	if err != nil {
		return nil, fmt.Errorf("index: open writer: %w", err)
	}
	writer.SetMaxOpenConns(1)
	writer.SetMaxIdleConns(1)
	ctx := context.Background()
	if err := writer.PingContext(ctx); err != nil {
		_ = writer.Close()
		return nil, fmt.Errorf("index: ping writer: %w", err)
	}
	if err := initBaseSchema(ctx, writer); err != nil {
		_ = writer.Close()
		return nil, err
	}
	storeCtx, cancel := context.WithCancel(context.Background())
	store := &Store{
		dbPath:    dbPath,
		writer:    writer,
		opts:      opts,
		ctx:       storeCtx,
		cancel:    cancel,
		readStmts: make(map[string]*sql.Stmt),
		gens:      make(map[string]uint64),
		graphs:    make(map[string]*cachedGraph),
		charCache: make(map[string]*charCache),
	}

	needDrift := false
	if opts.Embedder != nil && opts.Embedder.Dim() > 0 {
		dim := opts.Embedder.Dim()
		modelName := opts.Embedder.Model()
		storedModel, hasModel, err := getMeta(ctx, writer, "embed_model")
		if err != nil {
			cancel()
			_ = writer.Close()
			return nil, fmt.Errorf("index: read embed meta: %w", err)
		}
		storedDimRaw, hasDim, err := getMeta(ctx, writer, "embed_dim")
		if err != nil {
			cancel()
			_ = writer.Close()
			return nil, fmt.Errorf("index: read embed meta: %w", err)
		}
		hasVecTable, err := tableExists(ctx, writer, "notes_vec")
		if err != nil {
			cancel()
			_ = writer.Close()
			return nil, fmt.Errorf("index: inspect notes_vec: %w", err)
		}
		storedVecSchema, hasVecSchema, err := getMeta(ctx, writer, "vec_schema")
		if err != nil {
			cancel()
			_ = writer.Close()
			return nil, fmt.Errorf("index: read embed meta: %w", err)
		}
		storedDim, convErr := strconv.Atoi(storedDimRaw)
		switch {
		case hasModel && hasDim && convErr == nil && storedModel == modelName && storedDim == dim &&
			hasVecTable && hasVecSchema && storedVecSchema == vecSchemaPartitioned:
			store.vecReady.Store(true)
		case !hasModel && !hasDim && !hasVecTable:
			var count int
			if err := writer.QueryRowContext(ctx, `SELECT COUNT(*) FROM notes`).Scan(&count); err != nil {
				cancel()
				_ = writer.Close()
				return nil, fmt.Errorf("index: count notes: %w", err)
			}
			if count == 0 {
				if _, err := writer.ExecContext(ctx, createVecTableSQL(dim)); err != nil {
					cancel()
					_ = writer.Close()
					return nil, fmt.Errorf("index: create notes_vec: %w", err)
				}
				if err := setMeta(ctx, writer, "embed_model", modelName); err != nil {
					cancel()
					_ = writer.Close()
					return nil, fmt.Errorf("index: write embed meta: %w", err)
				}
				if err := setMeta(ctx, writer, "embed_dim", strconv.Itoa(dim)); err != nil {
					cancel()
					_ = writer.Close()
					return nil, fmt.Errorf("index: write embed meta: %w", err)
				}
				if err := setMeta(ctx, writer, "vec_schema", vecSchemaPartitioned); err != nil {
					cancel()
					_ = writer.Close()
					return nil, fmt.Errorf("index: write embed meta: %w", err)
				}
				store.vecReady.Store(true)
			} else {
				needDrift = true
			}
		default:
			needDrift = true
		}
		if needDrift && hasVecTable {
			if _, err := writer.ExecContext(ctx, `DROP TABLE IF EXISTS notes_vec`); err != nil {
				cancel()
				_ = writer.Close()
				return nil, fmt.Errorf("index: reset stale notes_vec: %w", err)
			}
		}
	}

	reader, err := sql.Open("sqlite", openDSN(dbPath, true))
	if err != nil {
		cancel()
		_ = writer.Close()
		return nil, fmt.Errorf("index: open reader: %w", err)
	}
	reader.SetMaxOpenConns(4)
	reader.SetMaxIdleConns(4)
	if err := reader.PingContext(ctx); err != nil {
		_ = reader.Close()
		cancel()
		_ = writer.Close()
		return nil, fmt.Errorf("index: ping reader: %w", err)
	}
	store.reader = reader

	if needDrift {
		store.wg.Add(1)
		go func() {
			defer store.wg.Done()
			store.rebuildVectors()
		}()
	}
	return store, nil
}

func initBaseSchema(ctx context.Context, db *sql.DB) error {
	for _, stmt := range schemaStatements {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("index: init schema: %w", err)
		}
	}
	if _, err := db.ExecContext(ctx, secureDeleteFTS); err != nil {
		return fmt.Errorf("index: enable fts secure-delete: %w", err)
	}
	if err := setMeta(ctx, db, "schema_version", schemaVersion); err != nil {
		return fmt.Errorf("index: write schema version: %w", err)
	}
	return nil
}

func (s *Store) readerStmt(ctx context.Context, query string) (*sql.Stmt, error) {
	s.stmtMu.Lock()
	defer s.stmtMu.Unlock()
	if s.closed.Load() || s.readStmts == nil {
		return nil, errStoreClosed
	}
	if stmt, ok := s.readStmts[query]; ok {
		return stmt, nil
	}
	stmt, err := s.reader.PrepareContext(ctx, query)
	if err != nil {
		return nil, err
	}
	s.readStmts[query] = stmt
	return stmt, nil
}

func (s *Store) readerQuery(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	stmt, err := s.readerStmt(ctx, query)
	if err != nil {
		if errors.Is(err, errStoreClosed) {
			return nil, err
		}
		return s.reader.QueryContext(ctx, query, args...)
	}
	return stmt.QueryContext(ctx, args...)
}

func (s *Store) Close() error {
	s.closeOnce.Do(func() {
		if s.cancel != nil {
			s.cancel()
		}
		s.wg.Wait()
		s.stmtMu.Lock()
		s.closed.Store(true)
		for _, stmt := range s.readStmts {
			_ = stmt.Close()
		}
		s.readStmts = nil
		s.stmtMu.Unlock()
		if s.reader != nil {
			if err := s.reader.Close(); err != nil && s.closeErr == nil {
				s.closeErr = err
			}
		}
		if s.writer != nil {
			if err := s.writer.Close(); err != nil && s.closeErr == nil {
				s.closeErr = err
			}
		}
	})
	return s.closeErr
}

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
	if _, err := tx.ExecContext(ctx, `INSERT INTO file_state(character, rel_path, content_hash, mod_time, size_bytes) VALUES (?, ?, ?, ?, ?)`,
		note.Character, note.RelPath, note.ContentHash, modMillis, note.SizeBytes); err != nil {
		return 0, err
	}
	if insertVec && len(vec) > 0 {
		if _, err := tx.ExecContext(ctx, `INSERT INTO notes_vec(note_id, character, embedding) VALUES (?, ?, ?)`, id, note.Character, encodeVector(vec)); err != nil {
			return 0, err
		}
	}
	return id, nil
}

func (s *Store) UpsertNote(ctx context.Context, note model.Note) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(note.Character) == "" || strings.TrimSpace(note.RelPath) == "" {
		return fmt.Errorf("%w: note character and rel_path are required", model.ErrInvalidInput)
	}
	normalizeNote(&note, note.Character)
	vecReady := s.vecReady.Load()
	var vec []float32
	if vecReady && s.opts.Embedder != nil &&
		note.Frontmatter.InvalidAt == nil && note.Category != model.CategoryDreams {
		raw, err := s.opts.Embedder.Embed(ctx, noteEmbedText(note))
		if err == nil {
			if v, ok := l2Normalize(raw); ok && len(v) == s.opts.Embedder.Dim() {
				vec = v
			}
		}
	}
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
	old, err := findOldNotesTx(ctx, tx, note.Character, note.RelPath, note.Frontmatter.ID)
	if err != nil {
		return err
	}
	if err := deleteNoteRowsTx(ctx, tx, note.Character, old, vecExists); err != nil {
		return err
	}
	if _, err := insertNoteTx(ctx, tx, note, vec, vecReady && vecExists); err != nil {
		return err
	}
	if err := rebuildEdgesTx(ctx, tx, note.Character); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	committed = true
	s.invalidateGraph(note.Character)
	return nil
}

func (s *Store) invalidateGraph(character string) {
	s.genMu.Lock()
	s.gens[character]++
	s.charMu.Lock()
	delete(s.charCache, character)
	s.charMu.Unlock()
	s.graphMu.Lock()
	delete(s.graphs, character)
	s.graphMu.Unlock()
	s.genMu.Unlock()
}

func (s *Store) currentGen(character string) uint64 {
	s.genMu.Lock()
	defer s.genMu.Unlock()
	return s.gens[character]
}

func (s *Store) DeleteNote(ctx context.Context, character, relPath string, hardDelete bool) error {
	if ctx == nil {
		ctx = context.Background()
	}
	relPath = cleanRelPath(relPath)
	if strings.TrimSpace(character) == "" || relPath == "" {
		return fmt.Errorf("%w: character and rel_path are required", model.ErrInvalidInput)
	}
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
	old, err := findOldNotesTx(ctx, tx, character, relPath, "")
	if err != nil {
		return err
	}
	if len(old) == 0 {
		return tx.Rollback()
	}
	vecExists, err := tableExists(ctx, tx, "notes_vec")
	if err != nil {
		return err
	}
	if hardDelete {
		if err := deleteNoteRowsTx(ctx, tx, character, old, vecExists); err != nil {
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
		return s.checkpointTruncate(ctx)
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

func (s *Store) checkpointTruncate(ctx context.Context) error {
	for attempt := 0; attempt < walCheckpointTries; attempt++ {
		var busy, logFrames, checkpointed int
		if err := s.writer.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &logFrames, &checkpointed); err != nil {
			return fmt.Errorf("index: wal checkpoint: %w", err)
		}
		if busy == 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Millisecond):
		}
	}
	return errors.New("index: wal checkpoint remained busy")
}

func (s *Store) Rebuild(ctx context.Context, character string, notes []model.Note) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(character) == "" {
		return fmt.Errorf("%w: character is required", model.ErrInvalidInput)
	}
	prepared := make([]model.Note, 0, len(notes))
	seenIDs := make(map[string]struct{}, len(notes))
	seenRelPaths := make(map[string]struct{}, len(notes))
	for i := range notes {
		note := notes[i]
		note.Character = character
		normalizeNote(&note, character)
		if note.RelPath == "" {
			return fmt.Errorf("%w: note rel_path is required", model.ErrInvalidInput)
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
	vecReady := s.vecReady.Load() && s.opts.Embedder != nil
	vecs := make([][]float32, len(prepared))
	if vecReady {
		dim := s.opts.Embedder.Dim()
		for i := range prepared {
			if prepared[i].Frontmatter.InvalidAt != nil || prepared[i].Category == model.CategoryDreams {
				continue
			}
			raw, err := s.opts.Embedder.Embed(ctx, noteEmbedText(prepared[i]))
			if err != nil {
				continue
			}
			if v, ok := l2Normalize(raw); ok && len(v) == dim {
				vecs[i] = v
			}
		}
	}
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
	rows, err := tx.QueryContext(ctx, `SELECT id FROM notes WHERE character = ?`, character)
	if err != nil {
		return err
	}
	var oldIDs []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		oldIDs = append(oldIDs, id)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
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
	if _, err := tx.ExecContext(ctx, `DELETE FROM triggers WHERE character = ?`, character); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM file_state WHERE character = ?`, character); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM edges WHERE character = ?`, character); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM notes WHERE character = ?`, character); err != nil {
		return err
	}
	for i := range prepared {
		if _, err := insertNoteTx(ctx, tx, prepared[i], vecs[i], vecReady && vecExists); err != nil {
			return err
		}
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
	type embeddingKey struct {
		character   string
		relPath     string
		contentHash string
	}
	type target struct {
		id       int64
		key      noteKey
		embedKey embeddingKey
		text     string
	}
	loadTargets := func() ([]target, error) {
		rows, err := s.writer.QueryContext(ctx,
			`SELECT id, character, note_id, rel_path, content_hash, title, body FROM notes WHERE invalid_at IS NULL AND category != 'dreams' ORDER BY id`)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var out []target
		for rows.Next() {
			var item target
			var title, body string
			if err := rows.Scan(&item.id, &item.key.character, &item.key.id, &item.embedKey.relPath, &item.embedKey.contentHash, &title, &body); err != nil {
				return nil, err
			}
			item.embedKey.character = item.key.character
			item.text = title + "\n" + body
			out = append(out, item)
		}
		return out, rows.Err()
	}
	vectors := make(map[embeddingKey][]float32)
	embedMissing := func(targets []target) bool {
		for _, item := range targets {
			if _, ok := vectors[item.embedKey]; ok {
				continue
			}
			if ctx.Err() != nil {
				return false
			}
			raw, err := s.opts.Embedder.Embed(ctx, item.text)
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

	for attempt := 0; attempt < 6; attempt++ {
		targets, err := loadTargets()
		if err != nil {
			return
		}
		if !embedMissing(targets) {
			return
		}
		s.writeMu.Lock()
		if ctx.Err() != nil {
			s.writeMu.Unlock()
			return
		}
		current, err := loadTargets()
		if err != nil {
			s.writeMu.Unlock()
			return
		}
		missing := false
		for _, item := range current {
			if _, ok := vectors[item.embedKey]; !ok {
				missing = true
				break
			}
		}
		if missing {
			s.writeMu.Unlock()
			continue
		}
		tx, err := s.writer.BeginTx(ctx, nil)
		if err != nil {
			s.writeMu.Unlock()
			return
		}
		committed := false
		defer func() {
			if !committed {
				_ = tx.Rollback()
			}
		}()
		if _, err := tx.ExecContext(ctx, `DROP TABLE IF EXISTS notes_vec`); err != nil {
			s.writeMu.Unlock()
			return
		}
		if _, err := tx.ExecContext(ctx, createVecTableSQL(dim)); err != nil {
			s.writeMu.Unlock()
			return
		}
		stmt, err := tx.PrepareContext(ctx, `INSERT INTO notes_vec(note_id, character, embedding) VALUES(?, ?, ?)`)
		if err != nil {
			s.writeMu.Unlock()
			return
		}
		for _, item := range current {
			vec := vectors[item.embedKey]
			if len(vec) == 0 {
				continue
			}
			if _, err := stmt.ExecContext(ctx, item.id, item.key.character, encodeVector(vec)); err != nil {
				_ = stmt.Close()
				s.writeMu.Unlock()
				return
			}
		}
		if err := stmt.Close(); err != nil {
			s.writeMu.Unlock()
			return
		}
		if err := setMeta(ctx, tx, "embed_model", modelName); err != nil {
			s.writeMu.Unlock()
			return
		}
		if err := setMeta(ctx, tx, "embed_dim", strconv.Itoa(dim)); err != nil {
			s.writeMu.Unlock()
			return
		}
		if err := setMeta(ctx, tx, "vec_schema", vecSchemaPartitioned); err != nil {
			s.writeMu.Unlock()
			return
		}
		if err := tx.Commit(); err != nil {
			s.writeMu.Unlock()
			return
		}
		committed = true
		s.vecReady.Store(true)
		s.writeMu.Unlock()
		return
	}
}

func (s *Store) ResolvePathByID(ctx context.Context, character, id string) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var relPath string
	err := s.reader.QueryRowContext(ctx, `SELECT rel_path FROM notes WHERE character = ? AND note_id = ?`, character, id).Scan(&relPath)
	if errors.Is(err, sql.ErrNoRows) {
		return "", model.ErrNotFound
	}
	if err != nil {
		return "", err
	}
	return relPath, nil
}

func normalizeLinkTarget(target string) string {
	value := strings.TrimSpace(target)
	if idx := strings.Index(value, "|"); idx >= 0 {
		value = value[:idx]
	}
	if idx := strings.Index(value, "#"); idx >= 0 {
		value = value[:idx]
	}
	value = strings.ReplaceAll(value, `\`, "/")
	value = strings.TrimLeft(value, "/")
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	value = strings.TrimSuffix(strings.ToLower(value), ".md")
	if value == "" {
		return ""
	}
	return pathClean(value)
}

func pathClean(value string) string {
	cleaned := cleanRelPath(value)
	return strings.ToLower(cleaned)
}

func rebuildEdgesTx(ctx context.Context, tx *sql.Tx, character string) error {
	rows, err := tx.QueryContext(ctx, `SELECT note_id, rel_path, wikilinks FROM notes WHERE character = ? AND invalid_at IS NULL AND category != 'dreams' ORDER BY id`, character)
	if err != nil {
		return err
	}
	type edgeNode struct {
		id      string
		relPath string
		links   []model.Wikilink
	}
	var nodes []edgeNode
	for rows.Next() {
		var id, relPath, linksJSON string
		if err := rows.Scan(&id, &relPath, &linksJSON); err != nil {
			rows.Close()
			return err
		}
		nodes = append(nodes, edgeNode{id: id, relPath: relPath, links: unmarshalWikilinks(linksJSON)})
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	relMap := make(map[string]string, len(nodes))
	baseMap := make(map[string]string, len(nodes))
	addUnique := func(m map[string]string, key, id string) {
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
	for _, node := range nodes {
		relNoExt := strings.TrimSuffix(pathClean(node.relPath), ".md")
		if relNoExt != "" {
			relMap[relNoExt] = node.id
		}
		base := relNoExt
		if slash := strings.LastIndexByte(base, '/'); slash >= 0 {
			base = base[slash+1:]
		}
		addUnique(baseMap, base, node.id)
		if len(base) > 11 && base[4] == '-' && base[7] == '-' && base[10] == '_' {
			addUnique(baseMap, base[11:], node.id)
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM edges WHERE character = ?`, character); err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO edges(character, src_note_id, dst_note_id) VALUES (?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, node := range nodes {
		for _, wikilink := range node.links {
			target := normalizeLinkTarget(wikilink.Target)
			if target == "" {
				continue
			}
			dst := ""
			if resolved, ok := relMap[target]; ok && resolved != "" {
				dst = resolved
			} else if !strings.Contains(target, "/") {
				if resolved, ok := baseMap[target]; ok && resolved != "" {
					dst = resolved
				}
			}
			if dst == "" || dst == node.id {
				continue
			}
			if _, err := stmt.ExecContext(ctx, character, node.id, dst); err != nil {
				return err
			}
		}
	}
	return nil
}
