package policy

import (
	"strings"

	"github.com/yw0nam/yui-memory/internal/model"
)

func NormalizeBrowseScope(scope model.Scope) (model.Scope, error) {
	switch scope {
	case "", model.ScopePrivate:
		return model.ScopePrivate, nil
	case model.ScopeGroup:
		return model.ScopeGroup, nil
	default:
		return "", model.ErrInvalidInput
	}
}

func ShouldIncludeDreams(category model.Category, glob string) bool {
	if category == model.CategoryDreams {
		return true
	}
	cleaned := strings.TrimSpace(strings.ReplaceAll(glob, `\`, "/"))
	return cleaned == string(model.CategoryDreams) || strings.HasPrefix(cleaned, string(model.CategoryDreams)+"/")
}

func effectivePolicy(rp model.RecallPolicy) model.RecallPolicy {
	if rp == "" {
		return model.RecallPolicyNormal
	}
	return rp
}

// CanList decides whether an owner note's metadata may appear in a browse listing.
// List is strictly owner-only; ask_first metadata appears only in private scope.
func CanList(p model.Principal, noteCharacter string, rp model.RecallPolicy, scope model.Scope) bool {
	if p.Character == "" || noteCharacter != p.Character {
		return false
	}
	rp = effectivePolicy(rp)
	if rp == model.RecallPolicyAskFirst {
		return scope == model.ScopePrivate
	}
	_, keep := FilterRecalledItem(p, model.RecallItem{
		SourceCharacter: noteCharacter,
		RecallPolicy:    rp,
	}, scope, true, false)
	return keep
}

// CanGrep decides whether an owner note's body may be searched by grep.
// ask_first notes are always skipped to prevent content oracle exfiltration.
func CanGrep(p model.Principal, noteCharacter string, rp model.RecallPolicy, scope model.Scope) bool {
	if p.Character == "" || noteCharacter != p.Character {
		return false
	}
	rp = effectivePolicy(rp)
	if rp == model.RecallPolicyAskFirst {
		return false
	}
	filtered, keep := FilterRecalledItem(p, model.RecallItem{
		SourceCharacter: noteCharacter,
		RecallPolicy:    rp,
	}, scope, true, false)
	return keep && !filtered.Redacted
}

// CanIncludeBacklink decides whether an incoming linking note may appear in read backlinks.
func CanIncludeBacklink(p model.Principal, srcCharacter string, rp model.RecallPolicy, scope model.Scope) bool {
	return CanGrep(p, srcCharacter, rp, scope)
}
