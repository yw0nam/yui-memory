package sanitize

import (
	"regexp"
	"strings"

	"golang.org/x/text/unicode/norm"
)

const signalPayloadLimit = 300

var clientContextTagRe = regexp.MustCompile(`(?i)</?client_context>`)

func CleanQuery(raw string) string {
	normalized := norm.NFKC.String(raw)
	lines := strings.Split(normalized, "\n")
	out := make([]string, 0, len(lines))
	inside := false
	keepIndented := false

	processSegment := func(segment string) {
		segment = strings.TrimRight(segment, "\r")
		if !inside {
			out = append(out, segment)
			return
		}
		if strings.TrimSpace(segment) == "" {
			return
		}
		if segment[0] == ' ' || segment[0] == '\t' {
			if keepIndented {
				out = append(out, segment)
			}
			return
		}
		trimmed := strings.TrimSpace(segment)
		lower := strings.ToLower(trimmed)
		switch {
		case strings.HasPrefix(lower, "overheard:"):
			keepIndented = true
			out = append(out, segment)
		case strings.HasPrefix(lower, "frontmost:"),
			strings.HasPrefix(lower, "trigger:"),
			strings.HasPrefix(lower, "cue note"):
			keepIndented = false
			out = append(out, segment)
		case strings.HasPrefix(lower, "signal ["):
			keepIndented = false
			out = append(out, truncateSignal(segment))
		default:
			keepIndented = false
		}
	}

	for _, line := range lines {
		line = strings.TrimRight(line, "\r")
		matches := clientContextTagRe.FindAllStringIndex(line, -1)
		if len(matches) == 0 {
			processSegment(line)
			continue
		}
		pos := 0
		for _, match := range matches {
			processSegment(line[pos:match[0]])
			tag := strings.ToLower(line[match[0]:match[1]])
			inside = !strings.HasPrefix(tag, "</")
			keepIndented = false
			pos = match[1]
		}
		processSegment(line[pos:])
	}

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
