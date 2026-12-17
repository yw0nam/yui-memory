package index

import (
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"path"
	"path/filepath"
	"reflect"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"
	_ "modernc.org/sqlite"     // Register pure-Go SQLite driver.
	_ "modernc.org/sqlite/vec" // Register pure-Go sqlite-vec extension.

	"github.com/yw0nam/yui-memory/internal/model"
)

const (
	schemaVersion        = "1"
	defaultMaxTokens     = 1200
	pinnedTokenCap       = 400
	defaultRemindWin     = 24 * time.Hour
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

type Embedder interface {
	Model() string
	Dim() int
	Embed(ctx context.Context, text string) ([]float32, error)
}

type Reranker interface {
	Rerank(ctx context.Context, query string, docs []string) ([]model.RerankScore, error)
}

type Options struct {
	Embedder     Embedder
	Reranker     Reranker
	RemindWindow time.Duration
}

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

func l2Normalize(vec []float32) ([]float32, bool) {
	if len(vec) == 0 {
		return nil, false
	}
	var sumSquares float64
	for _, value := range vec {
		if math.IsNaN(float64(value)) || math.IsInf(float64(value), 0) {
			return nil, false
		}
		sumSquares += float64(value) * float64(value)
	}
	if sumSquares == 0 {
		return nil, false
	}
	norm := math.Sqrt(sumSquares)
	out := make([]float32, len(vec))
	for i, value := range vec {
		out[i] = float32(float64(value) / norm)
	}
	return out, true
}

func encodeVector(vec []float32) []byte {
	buf := make([]byte, 4*len(vec))
	for i, value := range vec {
		binary.LittleEndian.PutUint32(buf[4*i:], math.Float32bits(value))
	}
	return buf
}

func isCJK(r rune) bool {
	return unicode.Is(unicode.Han, r) ||
		unicode.Is(unicode.Hiragana, r) ||
		unicode.Is(unicode.Katakana, r) ||
		unicode.Is(unicode.Hangul, r)
}

func queryTokens(raw string) (ftsTerms, shortTerms []string) {
	seenFTS := make(map[string]struct{})
	addFTS := func(term string) {
		if len(ftsTerms) >= 48 {
			return
		}
		if _, ok := seenFTS[term]; ok {
			return
		}
		seenFTS[term] = struct{}{}
		ftsTerms = append(ftsTerms, term)
	}
	seenShort := make(map[string]struct{})
	addShort := func(term string) {
		runes := []rune(term)
		if len(runes) == 0 || len(runes) > 2 {
			return
		}
		for _, r := range runes {
			if !isCJK(r) {
				return
			}
		}
		if _, ok := seenShort[term]; ok {
			return
		}
		seenShort[term] = struct{}{}
		shortTerms = append(shortTerms, term)
	}
	var cjk, word []rune
	flushCJK := func() {
		if len(cjk) == 0 {
			return
		}
		if len(cjk) >= 3 {
			for i := 0; i+3 <= len(cjk); i++ {
				addFTS(string(cjk[i : i+3]))
			}
		} else {
			addShort(string(cjk))
		}
		cjk = cjk[:0]
	}
	flushWord := func() {
		if len(word) == 0 {
			return
		}
		lower := strings.ToLower(string(word))
		if len([]rune(lower)) >= 3 {
			addFTS(lower)
		}
		word = word[:0]
	}
	for _, r := range raw {
		switch {
		case isCJK(r):
			flushWord()
			cjk = append(cjk, r)
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			flushCJK()
			word = append(word, r)
		default:
			flushCJK()
			flushWord()
		}
	}
	flushCJK()
	flushWord()
	return ftsTerms, shortTerms
}

func buildFTSQuery(terms []string) string {
	quoted := make([]string, 0, len(terms))
	for _, term := range terms {
		quoted = append(quoted, `"`+strings.ReplaceAll(term, `"`, `""`)+`"`)
	}
	return strings.Join(quoted, " OR ")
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

func estimateTokens(text string) int {
	count := 0
	for _, r := range text {
		if !unicode.IsSpace(r) {
			count++
		}
	}
	if count == 0 {
		return 0
	}
	return (count + 3) / 4
}

func truncateToTokenCap(text string, capTokens int) string {
	maxRunes := capTokens * 4
	runes := []rune(text)
	if len(runes) <= maxRunes {
		return text
	}
	return string(runes[:maxRunes])
}

func normalizeMatchText(value string) string {
	return strings.ToLower(norm.NFKC.String(value))
}

func cleanRelPath(relPath string) string {
	cleaned := path.Clean(strings.ReplaceAll(relPath, `\`, "/"))
	cleaned = strings.TrimLeft(cleaned, "/")
	if cleaned == "." {
		return ""
	}
	return cleaned
}

type categoryFilter struct {
	active bool
	cats   []model.Category
	set    map[model.Category]struct{}
}

func newCategoryFilter(categories []model.Category) categoryFilter {
	if len(categories) == 0 {
		return categoryFilter{}
	}
	filter := categoryFilter{active: true, set: make(map[model.Category]struct{}, len(categories))}
	for _, cat := range categories {
		if cat == "" {
			continue
		}
		if _, ok := filter.set[cat]; ok {
			continue
		}
		filter.set[cat] = struct{}{}
		filter.cats = append(filter.cats, cat)
	}
	if len(filter.set) == 0 {
		return categoryFilter{}
	}
	return filter
}

func (f categoryFilter) allows(cat model.Category) bool {
	if !f.active {
		return cat != model.CategoryDreams
	}
	_, ok := f.set[cat]
	return ok
}

func (f categoryFilter) sqlClause(alias string) (string, []any) {
	prefix := ""
	if alias != "" {
		prefix = alias + "."
	}
	if !f.active {
		return " AND " + prefix + "category != 'dreams'", nil
	}
	placeholders := make([]string, 0, len(f.cats))
	args := make([]any, 0, len(f.cats))
	for _, cat := range f.cats {
		placeholders = append(placeholders, "?")
		args = append(args, string(cat))
	}
	return " AND " + prefix + "category IN (" + strings.Join(placeholders, ", ") + ")", args
}

func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

func stringArgs(values []string) []any {
	args := make([]any, len(values))
	for i, value := range values {
		args[i] = value
	}
	return args
}
