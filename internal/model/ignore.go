package model

import "strings"

var ignoredExactSegments = map[string]struct{}{
	".git":            {},
	".obsidian":       {},
	".stfolder":       {},
	".stversions":     {},
	".stignore":       {},
	".DS_Store":       {},
	".yui-state.json": {},
}

func IsSyncConflictSegment(segment string) bool {
	return strings.Contains(strings.ToLower(segment), ".sync-conflict-")
}

func IsIgnoredSegment(segment string) bool {
	if _, ok := ignoredExactSegments[segment]; ok {
		return true
	}
	if strings.HasPrefix(segment, ".yui-tmp-") ||
		strings.HasPrefix(segment, ".syncthing.") ||
		strings.HasPrefix(segment, "~syncthing~") {
		return true
	}
	return IsSyncConflictSegment(segment)
}

func IsIgnoredRelPath(rel string) bool {
	normalized := strings.ReplaceAll(rel, `\`, "/")
	for _, segment := range strings.Split(normalized, "/") {
		if segment == "" {
			continue
		}
		if IsIgnoredSegment(segment) {
			return true
		}
	}
	return false
}

func IsSyncConflictPath(rel string) bool {
	normalized := strings.ReplaceAll(rel, `\`, "/")
	for _, segment := range strings.Split(normalized, "/") {
		if IsSyncConflictSegment(segment) {
			return true
		}
	}
	return false
}
