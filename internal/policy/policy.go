package policy

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"path"
	"strings"

	"github.com/yw0nam/yui-memory/internal/model"
)

type Authenticator struct {
	entries []authEntry
}

type authEntry struct {
	hash      [sha256.Size]byte
	principal model.Principal
}

func IsSoulPath(relPath string) bool {
	cleaned := path.Clean(strings.ReplaceAll(relPath, `\`, "/"))
	cleaned = strings.TrimLeft(cleaned, "/")
	return strings.EqualFold(cleaned, "core/SOUL.md")
}

func NewAuthenticator(bindings []model.APIKeyBinding) *Authenticator {
	entries := make([]authEntry, 0, len(bindings))
	for _, binding := range bindings {
		entries = append(entries, authEntry{
			hash: sha256.Sum256([]byte(binding.Key)),
			principal: model.Principal{
				Character: binding.Character,
				CrossRead: cloneCrossRead(binding.CrossRead),
			},
		})
	}
	return &Authenticator{entries: entries}
}

func (a *Authenticator) AuthenticateToken(token string) (model.Principal, error) {
	if a == nil || token == "" || len(a.entries) == 0 {
		return model.Principal{}, model.ErrUnauthorized
	}
	sum := sha256.Sum256([]byte(token))
	match := -1
	for i := range a.entries {
		eq := subtle.ConstantTimeCompare(sum[:], a.entries[i].hash[:])
		if eq == 1 && match == -1 {
			match = i
		}
	}
	if match == -1 {
		return model.Principal{}, model.ErrUnauthorized
	}
	principal := a.entries[match].principal
	principal.CrossRead = cloneCrossRead(principal.CrossRead)
	return principal, nil
}

func cloneCrossRead(rules []model.CrossReadRule) []model.CrossReadRule {
	if rules == nil {
		return nil
	}
	out := make([]model.CrossReadRule, len(rules))
	for i, rule := range rules {
		out[i].Character = rule.Character
		if rule.AllowedTags != nil {
			tags := make([]string, len(rule.AllowedTags))
			copy(tags, rule.AllowedTags)
			out[i].AllowedTags = tags
		}
	}
	return out
}

type principalContextKey struct{}

func WithPrincipal(ctx context.Context, p model.Principal) context.Context {
	return context.WithValue(ctx, principalContextKey{}, p)
}

func PrincipalFromContext(ctx context.Context) (model.Principal, bool) {
	if ctx == nil {
		return model.Principal{}, false
	}
	p, ok := ctx.Value(principalContextKey{}).(model.Principal)
	return p, ok
}

func CanWrite(p model.Principal, targetCharacter, relPath string) error {
	if IsSoulPath(relPath) {
		return model.ErrSoulReadOnly
	}
	if p.Character == "" || p.Character != targetCharacter {
		return model.ErrCrossWriteForbidden
	}
	return nil
}

func AllowedReadCharacters(p model.Principal, includeCross bool) []string {
	chars := make([]string, 0, 1+len(p.CrossRead))
	seen := make(map[string]struct{}, 1+len(p.CrossRead))
	add := func(character string) {
		if character == "" {
			return
		}
		if _, ok := seen[character]; ok {
			return
		}
		seen[character] = struct{}{}
		chars = append(chars, character)
	}
	add(p.Character)
	if includeCross {
		for _, rule := range p.CrossRead {
			add(rule.Character)
		}
	}
	return chars
}

func FilterRecalledItem(p model.Principal, item model.RecallItem, scope model.Scope, explicit, confirmed bool) (model.RecallItem, bool) {
	recallPolicy := item.RecallPolicy
	if recallPolicy == "" {
		recallPolicy = model.RecallPolicyNormal
	}
	own := p.Character != "" && item.SourceCharacter == p.Character
	if !own {
		var rule *model.CrossReadRule
		for i := range p.CrossRead {
			if p.CrossRead[i].Character == item.SourceCharacter {
				rule = &p.CrossRead[i]
				break
			}
		}
		if item.Category == model.CategoryCore || item.Category == model.CategoryDreams {
			return model.RecallItem{}, false
		}
		if rule == nil || recallPolicy != model.RecallPolicyNormal {
			return model.RecallItem{}, false
		}
		if len(rule.AllowedTags) > 0 && !hasAnyTag(item.Tags, rule.AllowedTags) {
			return model.RecallItem{}, false
		}
		return fullItem(item), true
	}

	switch recallPolicy {
	case model.RecallPolicyNormal:
		return fullItem(item), true
	case model.RecallPolicyScopedImplicit:
		if scope == model.ScopePrivate {
			return fullItem(item), true
		}
	case model.RecallPolicyScopedExplicit:
		if scope == model.ScopePrivate && explicit {
			return fullItem(item), true
		}
	case model.RecallPolicyAskFirst:
		if confirmed {
			return fullItem(item), true
		}
		return redactedStub(item), true
	}
	return model.RecallItem{}, false
}

func hasAnyTag(tags, allowed []string) bool {
	for _, tag := range tags {
		for _, want := range allowed {
			if tag == want {
				return true
			}
		}
	}
	return false
}

func fullItem(item model.RecallItem) model.RecallItem {
	item.Redacted = false
	return item
}

func redactedStub(item model.RecallItem) model.RecallItem {
	return model.RecallItem{
		ID:              item.ID,
		RelPath:         item.RelPath,
		Category:        item.Category,
		Title:           item.Title,
		SourceCharacter: item.SourceCharacter,
		RecallPolicy:    item.RecallPolicy,
		Redacted:        true,
	}
}
