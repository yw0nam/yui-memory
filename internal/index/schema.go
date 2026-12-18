package index

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"     // Register pure-Go SQLite driver.
	_ "modernc.org/sqlite/vec" // Register pure-Go sqlite-vec extension.

	"github.com/yw0nam/yui-memory/internal/model"
)

const (
	schemaVersion        = "1"
	defaultMaxTokens     = 1200
	pinnedTokenCap       = 400
	defaultRemindWin     = 24 * time.Hour
	defaultOverdueGrace  = 7 * 24 * time.Hour
	rrfK                 = 60
	graphSeedLimit       = 10
	rerankLimit          = 25
	rerankTimeout        = 300 * time.Millisecond
	recallEmbedTimeout   = 500 * time.Millisecond
	graphHopScale        = 0.25
	hubMinDegree         = 15
	hubDegreeFraction    = 0.15
	vecKNN               = 25
	ftsResultLimit       = 30
	fallbackResultLimit  = 20
	walCheckpointTries   = 100
	vecSchemaPartitioned = "partitioned_v1"
)

var schemaStatements = []string{
	`CREATE TABLE IF NOT EXISTS index_meta (
		key TEXT PRIMARY KEY,
		value TEXT NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS notes (
		id INTEGER PRIMARY KEY,
		character TEXT NOT NULL,
		note_id TEXT NOT NULL,
		rel_path TEXT NOT NULL,
		category TEXT NOT NULL,
		title TEXT NOT NULL DEFAULT '',
		body TEXT NOT NULL DEFAULT '',
		tags TEXT NOT NULL DEFAULT '[]',
		triggers TEXT NOT NULL DEFAULT '[]',
		wikilinks TEXT NOT NULL DEFAULT '[]',
		recall_policy TEXT NOT NULL DEFAULT 'normal',
		invalid_at INTEGER,
		occurred_at INTEGER,
		due_at INTEGER,
		status TEXT NOT NULL DEFAULT '',
		priority INTEGER NOT NULL DEFAULT 0,
		content_hash TEXT NOT NULL DEFAULT '',
		mod_time INTEGER NOT NULL DEFAULT 0,
		size_bytes INTEGER NOT NULL DEFAULT 0,
		UNIQUE(character, note_id),
		UNIQUE(character, rel_path)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_notes_character ON notes(character)`,
	`CREATE INDEX IF NOT EXISTS idx_notes_active_count ON notes(character, invalid_at, category)`,
	`CREATE INDEX IF NOT EXISTS idx_notes_prospective_due ON notes(character, category, status, due_at)`,
	`CREATE VIRTUAL TABLE IF NOT EXISTS notes_fts USING fts5(
		title, tags, triggers, body,
		tokenize='trigram'
	)`,
	`CREATE TABLE IF NOT EXISTS edges (
		character TEXT NOT NULL,
		src_note_id TEXT NOT NULL,
		dst_note_id TEXT NOT NULL,
		PRIMARY KEY(character, src_note_id, dst_note_id)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_edges_character ON edges(character)`,
	`CREATE INDEX IF NOT EXISTS idx_edges_dst ON edges(character, dst_note_id)`,
	`CREATE TABLE IF NOT EXISTS triggers (
		id INTEGER PRIMARY KEY,
		character TEXT NOT NULL,
		note_id TEXT NOT NULL,
		pattern TEXT NOT NULL
	)`,
	`CREATE INDEX IF NOT EXISTS idx_triggers_character ON triggers(character)`,
	`CREATE TABLE IF NOT EXISTS file_state (
		character TEXT NOT NULL,
		rel_path TEXT NOT NULL,
		content_hash TEXT NOT NULL DEFAULT '',
		mod_time INTEGER NOT NULL DEFAULT 0,
		size_bytes INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY(character, rel_path)
	)`,
}

const secureDeleteFTS = `INSERT INTO notes_fts(notes_fts, rank) VALUES('secure-delete', 1)`

func createVecTableSQL(dim int) string {
	return fmt.Sprintf(`CREATE VIRTUAL TABLE notes_vec USING vec0(note_id INTEGER PRIMARY KEY, character TEXT PARTITION KEY, embedding float[%d] distance_metric=cosine)`, dim)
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

func openDSN(dbPath string, reader bool) string {
	abs, err := filepath.Abs(dbPath)
	if err != nil {
		abs = dbPath
	}
	u := &url.URL{Scheme: "file", Path: filepath.ToSlash(abs)}
	q := url.Values{}
	if reader {
		q.Set("mode", "ro")
		q.Add("_pragma", "query_only(1)")
		q.Add("_pragma", "busy_timeout(5000)")
	} else {
		q.Add("_pragma", "journal_mode(WAL)")
		q.Add("_pragma", "synchronous(NORMAL)")
		q.Add("_pragma", "busy_timeout(5000)")
		q.Add("_pragma", "foreign_keys(ON)")
		q.Add("_pragma", "secure_delete(ON)")
		q.Add("_pragma", "temp_store(MEMORY)")
	}
	u.RawQuery = q.Encode()
	return u.String()
}

type queryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func tableExists(ctx context.Context, q queryer, name string) (bool, error) {
	var found string
	err := q.QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type IN ('table','view') AND name = ?`, name).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

func getMeta(ctx context.Context, q queryer, key string) (string, bool, error) {
	var value string
	err := q.QueryRowContext(ctx, `SELECT value FROM index_meta WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return value, true, nil
}

func setMeta(ctx context.Context, e execer, key, value string) error {
	_, err := e.ExecContext(ctx, `INSERT INTO index_meta(key, value) VALUES(?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

const noteColumns = `character, note_id, rel_path, category, title, body, tags, triggers, wikilinks, recall_policy, invalid_at, occurred_at, due_at, status, priority`

func scanNote(scanner interface{ Scan(dest ...any) error }) (model.Note, error) {
	var (
		character, noteID, relPath, category, title, body string
		tagsJSON, triggersJSON, linksJSON                 string
		recallPolicy, status                              string
		invalidAt, occurredAt, dueAt                      sql.NullInt64
		priority                                          int
	)
	if err := scanner.Scan(&character, &noteID, &relPath, &category, &title, &body,
		&tagsJSON, &triggersJSON, &linksJSON, &recallPolicy,
		&invalidAt, &occurredAt, &dueAt, &status, &priority); err != nil {
		return model.Note{}, err
	}
	if recallPolicy == "" {
		recallPolicy = string(model.RecallPolicyNormal)
	}
	note := model.Note{
		Character: character,
		RelPath:   relPath,
		Category:  model.Category(category),
		Body:      body,
	}
	note.Frontmatter = model.Frontmatter{
		ID:           noteID,
		Title:        title,
		Tags:         unmarshalStrings(tagsJSON),
		Triggers:     unmarshalStrings(triggersJSON),
		RecallPolicy: model.RecallPolicy(recallPolicy),
		InvalidAt:    nullMillisToTime(invalidAt),
		OccurredAt:   nullMillisToTime(occurredAt),
		DueAt:        nullMillisToTime(dueAt),
		Status:       model.ProspectiveStatus(status),
		Priority:     priority,
	}
	note.Wikilinks = unmarshalWikilinks(linksJSON)
	return note, nil
}

func marshalStrings(values []string) string {
	if len(values) == 0 {
		return "[]"
	}
	data, err := json.Marshal(values)
	if err != nil {
		return "[]"
	}
	return string(data)
}

func unmarshalStrings(raw string) []string {
	if raw == "" || raw == "[]" {
		return nil
	}
	var values []string
	if err := json.Unmarshal([]byte(raw), &values); err != nil {
		return nil
	}
	return values
}

func marshalWikilinks(links []model.Wikilink) string {
	if len(links) == 0 {
		return "[]"
	}
	data, err := json.Marshal(links)
	if err != nil {
		return "[]"
	}
	return string(data)
}

func unmarshalWikilinks(raw string) []model.Wikilink {
	if raw == "" || raw == "[]" {
		return nil
	}
	var links []model.Wikilink
	if err := json.Unmarshal([]byte(raw), &links); err != nil {
		return nil
	}
	return links
}

func timeToMillis(value *time.Time) any {
	if value == nil {
		return nil
	}
	return value.UTC().UnixMilli()
}

func nullMillisToTime(value sql.NullInt64) *time.Time {
	if !value.Valid {
		return nil
	}
	t := time.UnixMilli(value.Int64).UTC()
	return &t
}

func cleanRelPath(relPath string) string {
	cleaned := path.Clean(strings.ReplaceAll(relPath, `\`, "/"))
	cleaned = strings.TrimLeft(cleaned, "/")
	if cleaned == "." {
		return ""
	}
	return cleaned
}
