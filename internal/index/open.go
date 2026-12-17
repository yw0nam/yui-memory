package index

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
)

func openWriter(ctx context.Context, dbPath string) (*sql.DB, error) {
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
	if err := writer.PingContext(ctx); err != nil {
		_ = writer.Close()
		return nil, fmt.Errorf("index: ping writer: %w", err)
	}
	if err := initBaseSchema(ctx, writer); err != nil {
		_ = writer.Close()
		return nil, err
	}
	return writer, nil
}

type embedMeta struct {
	model        string
	dimRaw       string
	hasModel     bool
	hasDim       bool
	hasVecTable  bool
	vecSchema    string
	hasVecSchema bool
}

func readEmbedMeta(ctx context.Context, writer *sql.DB) (embedMeta, error) {
	var meta embedMeta
	var err error
	meta.model, meta.hasModel, err = getMeta(ctx, writer, "embed_model")
	if err != nil {
		return embedMeta{}, fmt.Errorf("index: read embed meta: %w", err)
	}
	meta.dimRaw, meta.hasDim, err = getMeta(ctx, writer, "embed_dim")
	if err != nil {
		return embedMeta{}, fmt.Errorf("index: read embed meta: %w", err)
	}
	meta.hasVecTable, err = tableExists(ctx, writer, "notes_vec")
	if err != nil {
		return embedMeta{}, fmt.Errorf("index: inspect notes_vec: %w", err)
	}
	meta.vecSchema, meta.hasVecSchema, err = getMeta(ctx, writer, "vec_schema")
	if err != nil {
		return embedMeta{}, fmt.Errorf("index: read embed meta: %w", err)
	}
	return meta, nil
}

func prepareVectorIndex(ctx context.Context, writer *sql.DB, store *Store, opts Options) (bool, error) {
	if opts.Embedder == nil || opts.Embedder.Dim() <= 0 {
		return false, nil
	}
	dim := opts.Embedder.Dim()
	modelName := opts.Embedder.Model()
	meta, err := readEmbedMeta(ctx, writer)
	if err != nil {
		return false, err
	}
	storedDim, convErr := strconv.Atoi(meta.dimRaw)
	matched := meta.hasModel && meta.hasDim && convErr == nil && meta.model == modelName &&
		storedDim == dim && meta.hasVecTable && meta.hasVecSchema && meta.vecSchema == vecSchemaPartitioned
	if matched {
		store.vecReady.Store(true)
		return false, nil
	}
	if meta.hasModel || meta.hasDim || meta.hasVecTable {
		if meta.hasVecTable {
			if _, err := writer.ExecContext(ctx, `DROP TABLE IF EXISTS notes_vec`); err != nil {
				return false, fmt.Errorf("index: reset stale notes_vec: %w", err)
			}
		}
		return true, nil
	}
	var count int
	if err := writer.QueryRowContext(ctx, `SELECT COUNT(*) FROM notes`).Scan(&count); err != nil {
		return false, fmt.Errorf("index: count notes: %w", err)
	}
	if count != 0 {
		return true, nil
	}
	if err := createPartitionedVecTable(ctx, writer, modelName, dim); err != nil {
		return false, err
	}
	store.vecReady.Store(true)
	return false, nil
}

func createPartitionedVecTable(ctx context.Context, writer *sql.DB, modelName string, dim int) error {
	if _, err := writer.ExecContext(ctx, createVecTableSQL(dim)); err != nil {
		return fmt.Errorf("index: create notes_vec: %w", err)
	}
	if err := setMeta(ctx, writer, "embed_model", modelName); err != nil {
		return fmt.Errorf("index: write embed meta: %w", err)
	}
	if err := setMeta(ctx, writer, "embed_dim", strconv.Itoa(dim)); err != nil {
		return fmt.Errorf("index: write embed meta: %w", err)
	}
	if err := setMeta(ctx, writer, "vec_schema", vecSchemaPartitioned); err != nil {
		return fmt.Errorf("index: write embed meta: %w", err)
	}
	return nil
}

func (s *Store) openReader(ctx context.Context) error {
	reader, err := sql.Open("sqlite", openDSN(s.dbPath, true))
	if err != nil {
		return fmt.Errorf("index: open reader: %w", err)
	}
	reader.SetMaxOpenConns(4)
	reader.SetMaxIdleConns(4)
	if err := reader.PingContext(ctx); err != nil {
		_ = reader.Close()
		return fmt.Errorf("index: ping reader: %w", err)
	}
	s.reader = reader
	return nil
}

func isNilInterface(value any) bool {
	if value == nil {
		return true
	}
	rv := reflect.ValueOf(value)
	switch rv.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return rv.IsNil()
	}
	return false
}
