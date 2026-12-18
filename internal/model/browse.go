package model

import "time"

type ListSort string

const (
	ListSortUpdatedDesc  ListSort = "updated_desc"
	ListSortPathAsc      ListSort = "path_asc"
	ListSortOccurredDesc ListSort = "occurred_desc"
)

const (
	DefaultListLimit        = 50
	MaxListLimit            = 100
	DefaultGrepMaxMatches   = 20
	MaxGrepMaxMatches       = 100
	MaxGrepMatchesPerFile   = 20
	MaxGrepContextLines     = 3
	MaxGrepQueryBytes       = 256
	MaxGlobPatternBytes     = 256
	MaxGlobDoubleStars      = 4
	MaxGrepMatchLineBytes   = 240
	MaxGrepContextLineBytes = 120
	MaxGrepFilesScanned     = 2000
	MaxGrepResponseBytes    = 32 * 1024
	DefaultReadRangeLines   = 400
	MaxBacklinks            = 20
)

type NoteRef struct {
	ID       string   `json:"id"`
	RelPath  string   `json:"rel_path"`
	Category Category `json:"category"`
	Title    string   `json:"title"`
}

type NoteSummary struct {
	ID           string            `json:"id"`
	RelPath      string            `json:"rel_path"`
	Category     Category          `json:"category"`
	Title        string            `json:"title"`
	Tags         []string          `json:"tags,omitempty"`
	RecallPolicy RecallPolicy      `json:"recall_policy"`
	Status       ProspectiveStatus `json:"status,omitempty"`
	Priority     int               `json:"priority,omitempty"`
	OccurredAt   *time.Time        `json:"occurred_at,omitempty"`
	DueAt        *time.Time        `json:"due_at,omitempty"`
	InvalidAt    *time.Time        `json:"invalid_at,omitempty"`
	UpdatedAt    time.Time         `json:"updated_at"`
	SizeBytes    int64             `json:"size_bytes"`
}

type ListNotesQuery struct {
	Category       Category          `json:"category,omitempty"`
	Glob           string            `json:"glob,omitempty"`
	Status         ProspectiveStatus `json:"status,omitempty"`
	IncludeInvalid bool              `json:"include_invalid,omitempty"`
	Scope          Scope             `json:"scope,omitempty"`
	Sort           ListSort          `json:"sort,omitempty"`
	Limit          int               `json:"limit,omitempty"`
	Cursor         string            `json:"cursor,omitempty"`
}

type ListNotesResponse struct {
	Items      []NoteSummary `json:"items"`
	NextCursor string        `json:"next_cursor,omitempty"`
	Total      int           `json:"total"`
}

type GrepQuery struct {
	Query          string   `json:"query"`
	Regex          bool     `json:"regex,omitempty"`
	CaseSensitive  bool     `json:"case_sensitive,omitempty"`
	Category       Category `json:"category,omitempty"`
	Glob           string   `json:"glob,omitempty"`
	IncludeInvalid bool     `json:"include_invalid,omitempty"`
	Scope          Scope    `json:"scope,omitempty"`
	ContextLines   int      `json:"context_lines,omitempty"`
	MaxMatches     int      `json:"max_matches,omitempty"`
}

type GrepMatch struct {
	ID       string   `json:"id"`
	RelPath  string   `json:"rel_path"`
	Category Category `json:"category"`
	Title    string   `json:"title"`
	Line     int      `json:"line"`
	Text     string   `json:"text"`
	Before   []string `json:"before,omitempty"`
	After    []string `json:"after,omitempty"`
}

type GrepResponse struct {
	Matches      []GrepMatch `json:"matches"`
	ScannedFiles int         `json:"scanned_files"`
	Truncated    bool        `json:"truncated"`
}

type ReadNoteOptions struct {
	Character string `json:"character,omitempty"`
	Confirm   bool   `json:"confirm,omitempty"`
	StartLine int    `json:"start_line,omitempty"`
	EndLine   int    `json:"end_line,omitempty"`
	PathOnly  bool   `json:"-"`
}
