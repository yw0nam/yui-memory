package model

import (
	"errors"
	"time"
)

type Category string

const (
	CategoryCore        Category = "core"
	CategoryEpisodic    Category = "episodic"
	CategorySemantic    Category = "semantic"
	CategoryProcedural  Category = "procedural"
	CategoryProspective Category = "prospective"
	CategoryDreams      Category = "dreams"
)

type RecallPolicy string

const (
	RecallPolicyNormal         RecallPolicy = "normal"
	RecallPolicyScopedImplicit RecallPolicy = "scoped_implicit"
	RecallPolicyScopedExplicit RecallPolicy = "scoped_explicit"
	RecallPolicyAskFirst       RecallPolicy = "ask_first"
)

type ProspectiveStatus string

const (
	ProspectiveStatusOpen      ProspectiveStatus = "open"
	ProspectiveStatusCompleted ProspectiveStatus = "completed"
	ProspectiveStatusCancelled ProspectiveStatus = "cancelled"
	ProspectiveStatusSnoozed   ProspectiveStatus = "snoozed"
)

type Scope string

const (
	ScopePrivate Scope = "private"
	ScopeGroup   Scope = "group"
)

type AffectPAD struct {
	Pleasure  float64 `yaml:"pleasure" json:"pleasure"`
	Arousal   float64 `yaml:"arousal" json:"arousal"`
	Dominance float64 `yaml:"dominance" json:"dominance"`
}

type Frontmatter struct {
	ID             string            `yaml:"id,omitempty" json:"id"`
	Title          string            `yaml:"title,omitempty" json:"title"`
	Tags           []string          `yaml:"tags,omitempty" json:"tags,omitempty"`
	CreatedAt      time.Time         `yaml:"created_at,omitempty" json:"created_at"`
	UpdatedAt      time.Time         `yaml:"updated_at,omitempty" json:"updated_at"`
	OccurredAt     *time.Time        `yaml:"occurred_at,omitempty" json:"occurred_at,omitempty"`
	ValidAt        *time.Time        `yaml:"valid_at,omitempty" json:"valid_at,omitempty"`
	InvalidAt      *time.Time        `yaml:"invalid_at,omitempty" json:"invalid_at,omitempty"`
	Supersedes     []string          `yaml:"supersedes,omitempty" json:"supersedes,omitempty"`
	RecallPolicy   RecallPolicy      `yaml:"recall_policy,omitempty" json:"recall_policy"`
	AffectPAD      *AffectPAD        `yaml:"affect_pad,omitempty" json:"affect_pad,omitempty"`
	AffectResolved *bool             `yaml:"affect_resolved,omitempty" json:"affect_resolved,omitempty"`
	ResolutionNote string            `yaml:"resolution_note,omitempty" json:"resolution_note,omitempty"`
	Triggers       []string          `yaml:"triggers,omitempty" json:"triggers,omitempty"`
	Priority       int               `yaml:"priority,omitempty" json:"priority,omitempty"`
	DueAt          *time.Time        `yaml:"due_at,omitempty" json:"due_at,omitempty"`
	Status         ProspectiveStatus `yaml:"status,omitempty" json:"status,omitempty"`
}

type Wikilink struct {
	Raw     string `json:"raw"`
	Target  string `json:"target"`
	Alias   string `json:"alias,omitempty"`
	Heading string `json:"heading,omitempty"`
}

type Note struct {
	Character   string      `json:"character"`
	RelPath     string      `json:"rel_path"`
	Category    Category    `json:"category"`
	Frontmatter Frontmatter `json:"frontmatter"`
	Body        string      `json:"body"`
	Wikilinks   []Wikilink  `json:"wikilinks,omitempty"`
	ContentHash string      `json:"content_hash,omitempty"`
	ModTime     time.Time   `json:"mod_time"`
	SizeBytes   int64       `json:"size_bytes"`
}

// NoteView flattens Frontmatter fields to top-level JSON for REST and MCP responses.
type NoteView struct {
	Frontmatter
	Character   string     `json:"character"`
	RelPath     string     `json:"rel_path"`
	Category    Category   `json:"category"`
	Body        string     `json:"body"`
	Wikilinks   []Wikilink `json:"wikilinks,omitempty"`
	Backlinks   []NoteRef  `json:"backlinks,omitempty"`
	TotalLines  int        `json:"total_lines,omitempty"`
	StartLine   int        `json:"start_line,omitempty"`
	EndLine     int        `json:"end_line,omitempty"`
	Truncated   bool       `json:"truncated,omitempty"`
	ContentHash string     `json:"content_hash,omitempty"`
	ModTime     time.Time  `json:"mod_time"`
	SizeBytes   int64      `json:"size_bytes"`
}

func (n Note) View() NoteView {
	return NoteView{
		Frontmatter: n.Frontmatter,
		Character:   n.Character,
		RelPath:     n.RelPath,
		Category:    n.Category,
		Body:        n.Body,
		Wikilinks:   n.Wikilinks,
		ContentHash: n.ContentHash,
		ModTime:     n.ModTime,
		SizeBytes:   n.SizeBytes,
	}
}

type CrossReadRule struct {
	Character   string   `yaml:"character" json:"character"`
	AllowedTags []string `yaml:"allowed_tags,omitempty" json:"allowed_tags,omitempty"`
}

type APIKeyBinding struct {
	Key       string          `yaml:"key" json:"key"`
	Character string          `yaml:"character" json:"character"`
	CrossRead []CrossReadRule `yaml:"cross_read,omitempty" json:"cross_read,omitempty"`
}

type Principal struct {
	Character string          `json:"character"`
	CrossRead []CrossReadRule `json:"cross_read,omitempty"`
}

type RerankScore struct {
	Index int     `json:"index"`
	Score float64 `json:"score"`
}

type RecallQuery struct {
	Principal        Principal  `json:"principal,omitempty"`
	Query            string     `json:"query"`
	Scope            Scope      `json:"scope,omitempty"`
	Explicit         bool       `json:"explicit,omitempty"`
	IncludeCrossRead bool       `json:"include_cross_read,omitempty"`
	MaxTokens        int        `json:"max_tokens,omitempty"`
	Categories       []Category `json:"categories,omitempty"`
	ConfirmAskFirst  []string   `json:"confirm_ask_first,omitempty"`
	Now              time.Time  `json:"now,omitempty"`
}

type RecallItem struct {
	ID              string            `json:"id"`
	RelPath         string            `json:"rel_path"`
	Category        Category          `json:"category"`
	Title           string            `json:"title"`
	Body            string            `json:"body"`
	SourceCharacter string            `json:"source_character"`
	RecallPolicy    RecallPolicy      `json:"recall_policy"`
	Redacted        bool              `json:"redacted"`
	Lane            string            `json:"lane"`
	Score           float64           `json:"score"`
	TokenCount      int               `json:"token_count"`
	Tags            []string          `json:"tags,omitempty"`
	OccurredAt      *time.Time        `json:"occurred_at,omitempty"`
	DueAt           *time.Time        `json:"due_at,omitempty"`
	Status          ProspectiveStatus `json:"status,omitempty"`
}

type RecallResponse struct {
	Items          []RecallItem `json:"items"`
	TotalTokens    int          `json:"total_tokens"`
	SanitizedQuery string       `json:"sanitized_query"`
	Degraded       bool         `json:"degraded"`
	LatencyMS      int64        `json:"latency_ms"`
}

type Watermark struct {
	Source     string    `json:"source"`
	Cursor     string    `json:"cursor"`
	LastTurnID string    `json:"last_turn_id,omitempty"`
	UpdatedAt  time.Time `json:"updated_at"`
}

type DreamReport struct {
	Character               string    `json:"character"`
	DreamRelPath            string    `json:"dream_rel_path"`
	ScannedNotes            int       `json:"scanned_notes"`
	StaleCount              int       `json:"stale_count"`
	DuplicateGroups         int       `json:"duplicate_groups"`
	InvalidFrontmatterCount int       `json:"invalid_frontmatter_count,omitempty"`
	Watermark               Watermark `json:"watermark"`
	RanAt                   time.Time `json:"ran_at"`
}

var (
	ErrNotFound            = errors.New("not found")
	ErrForbidden           = errors.New("forbidden")
	ErrSoulReadOnly        = errors.New("soul is read-only")
	ErrCrossWriteForbidden = errors.New("cross-character write forbidden")
	ErrInvalidCategory     = errors.New("invalid category")
	ErrInvalidFrontmatter  = errors.New("invalid frontmatter")
	ErrInvalidInput        = errors.New("invalid input")
	ErrUnauthorized        = errors.New("unauthorized")
	ErrConflict            = errors.New("conflict")
	ErrPathEscape          = errors.New("path escape")
)
