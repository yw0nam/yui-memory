package sanitize

import (
	"regexp"
	"strings"

	"golang.org/x/text/unicode/norm"
)

const signalPayloadLimit = 300

var (
	clientContextTagRe = regexp.MustCompile(`(?i)</?client_context>`)
	postHistoryRe      = regexp.MustCompile(`(?ims)^<post_history_instructions>.*?</post_history_instructions>`)
)

func CleanQuery(raw string) string {
	normalized := postHistoryRe.ReplaceAllString(norm.NFKC.String(raw), "")
	lines := strings.Split(normalized, "\n")
	filter := &contextFilter{out: make([]string, 0, len(lines))}
	for _, line := range lines {
		filter.processLine(line)
	}
	return joinCleanedLines(filter.out)
}

type contextFilter struct {
	out          []string
	inside       bool
	keepIndented bool
}

func (f *contextFilter) processLine(line string) {
	line = strings.TrimRight(line, "\r")
	matches := clientContextTagRe.FindAllStringIndex(line, -1)
	if len(matches) == 0 {
		f.processSegment(line)
		return
	}
	pos := 0
	for _, match := range matches {
		f.processSegment(line[pos:match[0]])
		tag := strings.ToLower(line[match[0]:match[1]])
		f.inside = !strings.HasPrefix(tag, "</")
		f.keepIndented = false
		pos = match[1]
	}
	f.processSegment(line[pos:])
}

func (f *contextFilter) processSegment(segment string) {
	segment = strings.TrimRight(segment, "\r")
	if !f.inside {
		f.out = append(f.out, segment)
		return
	}
	if strings.TrimSpace(segment) == "" {
		return
	}
	if segment[0] == ' ' || segment[0] == '\t' {
		if f.keepIndented {
			f.out = append(f.out, segment)
		}
		return
	}
	f.processHeader(segment)
}

func (f *contextFilter) processHeader(segment string) {
	lower := strings.ToLower(strings.TrimSpace(segment))
	switch {
	case strings.HasPrefix(lower, "overheard:"):
		f.keepIndented = true
		f.out = append(f.out, segment)
	case strings.HasPrefix(lower, "frontmost:"),
		strings.HasPrefix(lower, "trigger:"),
		strings.HasPrefix(lower, "cue note"):
		f.keepIndented = false
		f.out = append(f.out, segment)
	case strings.HasPrefix(lower, "signal ["):
		f.keepIndented = false
		f.out = append(f.out, truncateSignal(segment))
	default:
		f.keepIndented = false
	}
}

func joinCleanedLines(out []string) string {
	final := make([]string, 0, len(out))
	lastBlank := false
	for _, line := range out {
		if strings.TrimSpace(line) == "" {
			if len(final) == 0 || lastBlank {
				continue
			}
			final = append(final, "")
			lastBlank = true
			continue
		}
		final = append(final, line)
		lastBlank = false
	}
	for len(final) > 0 && strings.TrimSpace(final[len(final)-1]) == "" {
		final = final[:len(final)-1]
	}
	return strings.Join(final, "\n")
}

func truncateSignal(line string) string {
	indentLen := len(line) - len(strings.TrimLeft(line, " \t"))
	indent := line[:indentLen]
	trimmed := line[indentLen:]
	if len(trimmed) < len("signal [") || !strings.EqualFold(trimmed[:len("signal [")], "signal [") {
		return line
	}
	closeIdx := strings.Index(trimmed, "]:")
	if closeIdx < 0 {
		return line
	}
	prefixEnd := closeIdx + 2
	for prefixEnd < len(trimmed) && (trimmed[prefixEnd] == ' ' || trimmed[prefixEnd] == '\t') {
		prefixEnd++
	}
	payload := []rune(trimmed[prefixEnd:])
	if len(payload) > signalPayloadLimit {
		payload = payload[:signalPayloadLimit]
	}
	return indent + trimmed[:prefixEnd] + string(payload)
}
