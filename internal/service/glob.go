package service

import (
	"path"
	"strings"

	"github.com/yw0nam/yui-memory/internal/model"
)

// ValidateGlob normalizes a glob pattern and rejects inputs unsafe or too costly to match.
func ValidateGlob(raw string) (string, error) {
	pattern := strings.TrimSpace(strings.ReplaceAll(raw, `\`, "/"))
	if pattern == "" {
		return "", nil
	}
	if len(pattern) > model.MaxGlobPatternBytes {
		return "", model.ErrInvalidInput
	}
	if strings.HasPrefix(pattern, "/") {
		return "", model.ErrInvalidInput
	}
	doubleStars := 0
	for _, seg := range strings.Split(pattern, "/") {
		if seg == ".." {
			return "", model.ErrInvalidInput
		}
		if seg == "**" {
			doubleStars++
			if doubleStars > model.MaxGlobDoubleStars {
				return "", model.ErrInvalidInput
			}
			continue
		}
		if _, err := path.Match(seg, ""); err != nil {
			return "", model.ErrInvalidInput
		}
	}
	return pattern, nil
}

// MatchGlob reports whether relPath matches pattern. Slash-free patterns match the basename;
// slash patterns match whole path segments with "**" spanning zero or more segments.
func MatchGlob(pattern, relPath string) (bool, error) {
	if pattern == "" {
		return true, nil
	}
	rel := strings.TrimLeft(strings.ReplaceAll(relPath, `\`, "/"), "/")
	if !strings.Contains(pattern, "/") {
		return path.Match(pattern, path.Base(rel))
	}
	patSegs := strings.Split(pattern, "/")
	pathSegs := strings.Split(rel, "/")
	for _, seg := range patSegs {
		if seg == "**" {
			continue
		}
		if _, err := path.Match(seg, ""); err != nil {
			return false, err
		}
	}
	return matchGlobSegments(patSegs, pathSegs)
}

// matchGlobSegments runs an O(P*S) DP over pattern and path segments.
func matchGlobSegments(patSegs, pathSegs []string) (bool, error) {
	p, s := len(patSegs), len(pathSegs)
	dp := make([][]bool, p+1)
	for i := range dp {
		dp[i] = make([]bool, s+1)
	}
	dp[p][s] = true
	for i := p - 1; i >= 0; i-- {
		if patSegs[i] == "**" {
			for j := s; j >= 0; j-- {
				dp[i][j] = dp[i+1][j] || (j < s && dp[i][j+1])
			}
			continue
		}
		for j := s - 1; j >= 0; j-- {
			if !dp[i+1][j+1] {
				continue
			}
			ok, err := path.Match(patSegs[i], pathSegs[j])
			if err != nil {
				return false, err
			}
			dp[i][j] = ok
		}
	}
	return dp[0][0], nil
}
