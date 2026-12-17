package index

import (
	"encoding/binary"
	"math"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/yw0nam/yui-memory/internal/model"
)

func isCJK(r rune) bool {
	return unicode.Is(unicode.Han, r) ||
		unicode.Is(unicode.Hiragana, r) ||
		unicode.Is(unicode.Katakana, r) ||
		unicode.Is(unicode.Hangul, r)
}

type queryTokenSet struct {
	ftsTerms   []string
	shortTerms []string
	seenFTS    map[string]struct{}
	seenShort  map[string]struct{}
}

func newQueryTokenSet() *queryTokenSet {
	return &queryTokenSet{
		seenFTS:   make(map[string]struct{}),
		seenShort: make(map[string]struct{}),
	}
}

func (t *queryTokenSet) addFTS(term string) {
	if len(t.ftsTerms) >= 48 {
		return
	}
	if _, ok := t.seenFTS[term]; ok {
		return
	}
	t.seenFTS[term] = struct{}{}
	t.ftsTerms = append(t.ftsTerms, term)
}

func (t *queryTokenSet) addShort(term string) {
	runes := []rune(term)
	if len(runes) == 0 || len(runes) > 2 {
		return
	}
	for _, r := range runes {
		if !isCJK(r) {
			return
		}
	}
	if _, ok := t.seenShort[term]; ok {
		return
	}
	t.seenShort[term] = struct{}{}
	t.shortTerms = append(t.shortTerms, term)
}

func (t *queryTokenSet) flushCJK(cjk []rune) []rune {
	if len(cjk) == 0 {
		return cjk
	}
	if len(cjk) >= 3 {
		for i := 0; i+3 <= len(cjk); i++ {
			t.addFTS(string(cjk[i : i+3]))
		}
	} else {
		t.addShort(string(cjk))
	}
	return cjk[:0]
}

func (t *queryTokenSet) flushWord(word []rune) []rune {
	if len(word) == 0 {
		return word
	}
	lower := strings.ToLower(string(word))
	if len([]rune(lower)) >= 3 {
		t.addFTS(lower)
	}
	return word[:0]
}

func queryTokens(raw string) (ftsTerms, shortTerms []string) {
	tokens := newQueryTokenSet()
	var cjk, word []rune
	for _, r := range raw {
		switch {
		case isCJK(r):
			word = tokens.flushWord(word)
			cjk = append(cjk, r)
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			cjk = tokens.flushCJK(cjk)
			word = append(word, r)
		default:
			cjk = tokens.flushCJK(cjk)
			word = tokens.flushWord(word)
		}
	}
	tokens.flushCJK(cjk)
	tokens.flushWord(word)
	return tokens.ftsTerms, tokens.shortTerms
}

func buildFTSQuery(terms []string) string {
	quoted := make([]string, 0, len(terms))
	for _, term := range terms {
		quoted = append(quoted, `"`+strings.ReplaceAll(term, `"`, `""`)+`"`)
	}
	return strings.Join(quoted, " OR ")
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
	length := math.Sqrt(sumSquares)
	out := make([]float32, len(vec))
	for i, value := range vec {
		out[i] = float32(float64(value) / length)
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
