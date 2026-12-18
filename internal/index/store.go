package index

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yw0nam/yui-memory/internal/model"
)

type Embedder interface {
	Model() string
	Dim() int
	Embed(ctx context.Context, text string) ([]float32, error)
}

type Reranker interface {
	Rerank(ctx context.Context, query string, docs []string) ([]model.RerankScore, error)
}

type Options struct {
	Embedder        Embedder
	Reranker        Reranker
	RemindWindow    time.Duration
	OverdueGrace    time.Duration
	OverdueGraceSet bool
}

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
	ctx := context.Background()
	writer, err := openWriter(ctx, dbPath)
	if err != nil {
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
	needDrift, err := prepareVectorIndex(ctx, writer, store, opts)
	if err != nil {
		cancel()
		_ = writer.Close()
		return nil, err
	}
	if err := store.openReader(ctx); err != nil {
		cancel()
		_ = writer.Close()
		return nil, err
	}
	if needDrift {
		store.startVectorRebuild()
	}
	return store, nil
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

func (s *Store) UpsertNote(ctx context.Context, note model.Note) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(note.Character) == "" || strings.TrimSpace(note.RelPath) == "" {
		return fmt.Errorf("%w: note character and rel_path are required", model.ErrInvalidInput)
	}
	normalizeNote(&note, note.Character)
	vecReady := s.vecReady.Load()
	vec := s.embedUpsertNote(ctx, note, vecReady)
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
	if err := applyDeleteTx(ctx, tx, character, old, vecExists, hardDelete); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	committed = true
	s.invalidateGraph(character)
	if hardDelete {
		return s.checkpointTruncate(ctx)
	}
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
