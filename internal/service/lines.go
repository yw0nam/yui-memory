package service

import (
	"strings"
	"unicode/utf8"

	"github.com/yw0nam/yui-memory/internal/model"
)

// SplitLines normalizes CRLF/CR line endings and drops a single trailing newline.
func SplitLines(body string) []string {
	if body == "" {
		return nil
	}
	norm := strings.ReplaceAll(body, "\r\n", "\n")
	norm = strings.ReplaceAll(norm, "\r", "\n")
	norm = strings.TrimSuffix(norm, "\n")
	return strings.Split(norm, "\n")
}

// SliceBodyLines returns 1-based inclusive lines from body, or the raw body when both bounds are zero.
func SliceBodyLines(body string, startLine, endLine int) (sliced string, totalLines, effectiveStart, effectiveEnd int, truncated bool, err error) {
	lines := SplitLines(body)
	totalLines = len(lines)
	if startLine == 0 && endLine == 0 {
		return body, totalLines, 0, 0, false, nil
	}
	if startLine < 0 || endLine < 0 || (startLine > 0 && endLine > 0 && endLine < startLine) {
		return "", totalLines, 0, 0, false, model.ErrInvalidInput
	}
	effectiveStart = startLine
	if effectiveStart == 0 {
		effectiveStart = 1
	}
	effectiveEnd = endLine
	if effectiveEnd == 0 {
		effectiveEnd = effectiveStart + model.DefaultReadRangeLines - 1
	}
	if effectiveStart > totalLines {
		return "", totalLines, effectiveStart, 0, false, nil
	}
	if effectiveEnd > totalLines {
		effectiveEnd = totalLines
	}
	truncated = effectiveEnd < totalLines
	return strings.Join(lines[effectiveStart-1:effectiveEnd], "\n"), totalLines, effectiveStart, effectiveEnd, truncated, nil
}

// TruncateUTF8 cuts s to at most maxBytes on a rune boundary, adding "..." when maxBytes allows.
func TruncateUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		if utf8.ValidString(s) {
			return s
		}
		return utf8Prefix(s, maxBytes)
	}
	suffix := ""
	limit := maxBytes
	if maxBytes >= 3 {
		suffix = "..."
		limit = maxBytes - 3
	}
	return utf8Prefix(s, limit) + suffix
}

// utf8Prefix returns the longest valid UTF-8 prefix of s within maxBytes, skipping invalid bytes.
func utf8Prefix(s string, maxBytes int) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			i++
			continue
		}
		if b.Len()+size > maxBytes {
			break
		}
		b.WriteString(s[i : i+size])
		i += size
	}
	return b.String()
}

// CenterMatchSnippet returns a UTF-8-safe window of line up to maxBytes centered on a match.
func CenterMatchSnippet(line string, matchStart, matchEnd, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if !utf8.ValidString(line) {
		line = strings.ToValidUTF8(line, "\uFFFD")
	}
	if len(line) <= maxBytes {
		return line
	}
	if maxBytes < len("......") {
		return TruncateUTF8(line, maxBytes)
	}
	ms, me := clampMatch(line, matchStart, matchEnd)
	content := maxBytes
	for i := 0; i < 4; i++ {
		start, end := centeredWindow(line, ms, me, content)
		total := end - start
		if start > 0 {
			total += 3
		}
		if end < len(line) {
			total += 3
		}
		if total <= maxBytes {
			return wrapWindow(line, start, end)
		}
		content -= total - maxBytes
		if content < 0 {
			content = 0
		}
	}
	return TruncateUTF8(line, maxBytes)
}

func clampMatch(line string, matchStart, matchEnd int) (int, int) {
	ms := matchStart
	if ms < 0 {
		ms = 0
	}
	if ms > len(line) {
		ms = len(line)
	}
	me := matchEnd
	if me < ms {
		me = ms
	}
	if me > len(line) {
		me = len(line)
	}
	for ms > 0 && ms < len(line) && !utf8.RuneStart(line[ms]) {
		ms--
	}
	for me < len(line) && !utf8.RuneStart(line[me]) {
		me++
	}
	return ms, me
}

func centeredWindow(s string, ms, me, contentMax int) (int, int) {
	if contentMax >= len(s) {
		return 0, len(s)
	}
	if contentMax <= 0 {
		return ms, ms
	}
	mid := ms + (me-ms)/2
	start := mid - contentMax/2
	end := start + contentMax
	if start < 0 {
		start, end = 0, contentMax
	}
	if end > len(s) {
		end = len(s)
		start = end - contentMax
	}
	for start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	if start > end {
		end = start
	}
	for end > start && end < len(s) && !utf8.RuneStart(s[end]) {
		end--
	}
	return start, end
}

func wrapWindow(line string, start, end int) string {
	var b strings.Builder
	if start > 0 {
		b.WriteString("...")
	}
	b.WriteString(line[start:end])
	if end < len(line) {
		b.WriteString("...")
	}
	return b.String()
}
