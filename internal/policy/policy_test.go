package policy

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/yw0nam/yui-memory/internal/model"
)

func TestIsSoulPath(t *testing.T) {
	tests := []struct {
		relPath string
		want    bool
	}{
		{relPath: "core/SOUL.md", want: true},
		{relPath: "./core/SOUL.md", want: true},
		{relPath: "core//SOUL.md", want: true},
		{relPath: "semantic/../core/SOUL.md", want: true},
		{relPath: "/core/SOUL.md", want: true},
		{relPath: `core\SOUL.md`, want: true},
		{relPath: "core/soul.md", want: true},
		{relPath: "CORE/SOUL.MD", want: true},
		{relPath: "core/SOUL.md.bak", want: false},
		{relPath: "semantic/SOUL.md", want: false},
		{relPath: "core/PINNED.md", want: false},
		{relPath: "", want: false},
	}
	for _, tt := range tests {
		if got := IsSoulPath(tt.relPath); got != tt.want {
			t.Errorf("IsSoulPath(%q) = %v, want %v", tt.relPath, got, tt.want)
		}
	}
}

func TestAuthenticatorAuthenticateToken(t *testing.T) {
	bindings := []model.APIKeyBinding{
		{
			Key:       "key-alice",
			Character: "alice",
			CrossRead: []model.CrossReadRule{
				{Character: "bob", AllowedTags: []string{"public"}},
			},
		},
		{Key: "key-bob", Character: "bob"},
	}
	auth := NewAuthenticator(bindings)

	got, err := auth.AuthenticateToken("key-alice")
	if err != nil {
		t.Fatalf("AuthenticateToken() error = %v", err)
	}
	want := model.Principal{
		Character: "alice",
		CrossRead: []model.CrossReadRule{
			{Character: "bob", AllowedTags: []string{"public"}},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("AuthenticateToken() = %#v, want %#v", got, want)
	}

	if _, err := auth.AuthenticateToken("key-bob"); err != nil {
		t.Fatalf("AuthenticateToken(bob) error = %v", err)
	}
}

func TestAuthenticatorCopiesCrossReadTags(t *testing.T) {
	tags := []string{"public"}
	bindings := []model.APIKeyBinding{
		{
			Key:       "key-alice",
			Character: "alice",
			CrossRead: []model.CrossReadRule{
				{Character: "bob", AllowedTags: tags},
			},
		},
	}
	auth := NewAuthenticator(bindings)

	first, err := auth.AuthenticateToken("key-alice")
	if err != nil {
		t.Fatalf("AuthenticateToken() error = %v", err)
	}
	tags[0] = "mutated-source"
	first.CrossRead[0].AllowedTags[0] = "mutated-principal"

	second, err := auth.AuthenticateToken("key-alice")
	if err != nil {
		t.Fatalf("AuthenticateToken() error = %v", err)
	}
	want := []string{"public"}
	if !reflect.DeepEqual(second.CrossRead[0].AllowedTags, want) {
		t.Fatalf("AllowedTags after caller mutation = %#v, want %#v", second.CrossRead[0].AllowedTags, want)
	}
}

func TestAuthenticatorRejectsUnknownToken(t *testing.T) {
	auth := NewAuthenticator([]model.APIKeyBinding{
		{Key: "key-alice", Character: "alice"},
	})
	tests := []struct {
		name  string
		token string
	}{
		{name: "wrong", token: "key-wrong"},
		{name: "prefix", token: "key-aemeat"},
		{name: "empty", token: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := auth.AuthenticateToken(tt.token)
			if !errors.Is(err, model.ErrUnauthorized) {
				t.Fatalf("AuthenticateToken() error = %v, want ErrUnauthorized", err)
			}
			if !reflect.DeepEqual(got, model.Principal{}) {
				t.Fatalf("AuthenticateToken() principal = %#v, want zero", got)
			}
		})
	}
}

func TestPrincipalContextRoundTrip(t *testing.T) {
	ctx := context.Background()
	if _, ok := PrincipalFromContext(ctx); ok {
		t.Fatal("PrincipalFromContext(empty ctx) ok = true, want false")
	}
	p := model.Principal{Character: "alice"}
	ctx = WithPrincipal(ctx, p)
	got, ok := PrincipalFromContext(ctx)
	if !ok {
		t.Fatal("PrincipalFromContext() ok = false, want true")
	}
	if !reflect.DeepEqual(got, p) {
		t.Fatalf("PrincipalFromContext() = %#v, want %#v", got, p)
	}
}

func TestCanWrite(t *testing.T) {
	alice := model.Principal{Character: "alice"}
	tests := []struct {
		name   string
		p      model.Principal
		target string
		rel    string
		want   error
	}{
		{name: "own note", p: alice, target: "alice", rel: "semantic/user.md", want: nil},
		{name: "soul", p: alice, target: "alice", rel: "core/SOUL.md", want: model.ErrSoulReadOnly},
		{name: "dot soul", p: alice, target: "alice", rel: "./core/SOUL.md", want: model.ErrSoulReadOnly},
		{name: "cleaned soul", p: alice, target: "alice", rel: "semantic/../core/SOUL.md", want: model.ErrSoulReadOnly},
		{name: "cross character", p: alice, target: "bob", rel: "semantic/user.md", want: model.ErrCrossWriteForbidden},
		{name: "empty principal", p: model.Principal{}, target: "alice", rel: "semantic/user.md", want: model.ErrCrossWriteForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := CanWrite(tt.p, tt.target, tt.rel)
			if !errors.Is(err, tt.want) {
				t.Fatalf("CanWrite() error = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestAllowedReadCharacters(t *testing.T) {
	p := model.Principal{
		Character: "alice",
		CrossRead: []model.CrossReadRule{
			{Character: "bob"},
			{Character: "charlie"},
			{Character: "bob"},
			{Character: ""},
		},
	}
	tests := []struct {
		name         string
		includeCross bool
		want         []string
	}{
		{name: "own only", includeCross: false, want: []string{"alice"}},
		{name: "with cross", includeCross: true, want: []string{"alice", "bob", "charlie"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := AllowedReadCharacters(p, tt.includeCross)
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("AllowedReadCharacters() = %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestFilterRecalledItemMatrix(t *testing.T) {
	principal := model.Principal{
		Character: "alice",
		CrossRead: []model.CrossReadRule{
			{Character: "bob", AllowedTags: []string{"public", "shared"}},
		},
	}
	occurred := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	due := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	tests := []struct {
		policy       model.RecallPolicy
		cross        bool
		scope        model.Scope
		explicit     bool
		confirmed    bool
		wantOK       bool
		wantRedacted bool
	}{
		{policy: model.RecallPolicyNormal, cross: false, scope: model.ScopePrivate, explicit: false, confirmed: false, wantOK: true, wantRedacted: false},
		{policy: model.RecallPolicyNormal, cross: false, scope: model.ScopePrivate, explicit: false, confirmed: true, wantOK: true, wantRedacted: false},
		{policy: model.RecallPolicyNormal, cross: false, scope: model.ScopePrivate, explicit: true, confirmed: false, wantOK: true, wantRedacted: false},
		{policy: model.RecallPolicyNormal, cross: false, scope: model.ScopePrivate, explicit: true, confirmed: true, wantOK: true, wantRedacted: false},
		{policy: model.RecallPolicyNormal, cross: false, scope: model.ScopeGroup, explicit: false, confirmed: false, wantOK: true, wantRedacted: false},
		{policy: model.RecallPolicyNormal, cross: false, scope: model.ScopeGroup, explicit: false, confirmed: true, wantOK: true, wantRedacted: false},
		{policy: model.RecallPolicyNormal, cross: false, scope: model.ScopeGroup, explicit: true, confirmed: false, wantOK: true, wantRedacted: false},
		{policy: model.RecallPolicyNormal, cross: false, scope: model.ScopeGroup, explicit: true, confirmed: true, wantOK: true, wantRedacted: false},
		{policy: model.RecallPolicyNormal, cross: true, scope: model.ScopePrivate, explicit: false, confirmed: false, wantOK: true, wantRedacted: false},
		{policy: model.RecallPolicyNormal, cross: true, scope: model.ScopePrivate, explicit: false, confirmed: true, wantOK: true, wantRedacted: false},
		{policy: model.RecallPolicyNormal, cross: true, scope: model.ScopePrivate, explicit: true, confirmed: false, wantOK: true, wantRedacted: false},
		{policy: model.RecallPolicyNormal, cross: true, scope: model.ScopePrivate, explicit: true, confirmed: true, wantOK: true, wantRedacted: false},
		{policy: model.RecallPolicyNormal, cross: true, scope: model.ScopeGroup, explicit: false, confirmed: false, wantOK: true, wantRedacted: false},
		{policy: model.RecallPolicyNormal, cross: true, scope: model.ScopeGroup, explicit: false, confirmed: true, wantOK: true, wantRedacted: false},
		{policy: model.RecallPolicyNormal, cross: true, scope: model.ScopeGroup, explicit: true, confirmed: false, wantOK: true, wantRedacted: false},
		{policy: model.RecallPolicyNormal, cross: true, scope: model.ScopeGroup, explicit: true, confirmed: true, wantOK: true, wantRedacted: false},
		{policy: model.RecallPolicyScopedImplicit, cross: false, scope: model.ScopePrivate, explicit: false, confirmed: false, wantOK: true, wantRedacted: false},
		{policy: model.RecallPolicyScopedImplicit, cross: false, scope: model.ScopePrivate, explicit: false, confirmed: true, wantOK: true, wantRedacted: false},
		{policy: model.RecallPolicyScopedImplicit, cross: false, scope: model.ScopePrivate, explicit: true, confirmed: false, wantOK: true, wantRedacted: false},
		{policy: model.RecallPolicyScopedImplicit, cross: false, scope: model.ScopePrivate, explicit: true, confirmed: true, wantOK: true, wantRedacted: false},
		{policy: model.RecallPolicyScopedImplicit, cross: false, scope: model.ScopeGroup, explicit: false, confirmed: false, wantOK: false, wantRedacted: false},
		{policy: model.RecallPolicyScopedImplicit, cross: false, scope: model.ScopeGroup, explicit: false, confirmed: true, wantOK: false, wantRedacted: false},
		{policy: model.RecallPolicyScopedImplicit, cross: false, scope: model.ScopeGroup, explicit: true, confirmed: false, wantOK: false, wantRedacted: false},
		{policy: model.RecallPolicyScopedImplicit, cross: false, scope: model.ScopeGroup, explicit: true, confirmed: true, wantOK: false, wantRedacted: false},
		{policy: model.RecallPolicyScopedImplicit, cross: true, scope: model.ScopePrivate, explicit: false, confirmed: false, wantOK: false, wantRedacted: false},
		{policy: model.RecallPolicyScopedImplicit, cross: true, scope: model.ScopePrivate, explicit: false, confirmed: true, wantOK: false, wantRedacted: false},
		{policy: model.RecallPolicyScopedImplicit, cross: true, scope: model.ScopePrivate, explicit: true, confirmed: false, wantOK: false, wantRedacted: false},
		{policy: model.RecallPolicyScopedImplicit, cross: true, scope: model.ScopePrivate, explicit: true, confirmed: true, wantOK: false, wantRedacted: false},
		{policy: model.RecallPolicyScopedImplicit, cross: true, scope: model.ScopeGroup, explicit: false, confirmed: false, wantOK: false, wantRedacted: false},
		{policy: model.RecallPolicyScopedImplicit, cross: true, scope: model.ScopeGroup, explicit: false, confirmed: true, wantOK: false, wantRedacted: false},
		{policy: model.RecallPolicyScopedImplicit, cross: true, scope: model.ScopeGroup, explicit: true, confirmed: false, wantOK: false, wantRedacted: false},
		{policy: model.RecallPolicyScopedImplicit, cross: true, scope: model.ScopeGroup, explicit: true, confirmed: true, wantOK: false, wantRedacted: false},
		{policy: model.RecallPolicyScopedExplicit, cross: false, scope: model.ScopePrivate, explicit: false, confirmed: false, wantOK: false, wantRedacted: false},
		{policy: model.RecallPolicyScopedExplicit, cross: false, scope: model.ScopePrivate, explicit: false, confirmed: true, wantOK: false, wantRedacted: false},
		{policy: model.RecallPolicyScopedExplicit, cross: false, scope: model.ScopePrivate, explicit: true, confirmed: false, wantOK: true, wantRedacted: false},
		{policy: model.RecallPolicyScopedExplicit, cross: false, scope: model.ScopePrivate, explicit: true, confirmed: true, wantOK: true, wantRedacted: false},
		{policy: model.RecallPolicyScopedExplicit, cross: false, scope: model.ScopeGroup, explicit: false, confirmed: false, wantOK: false, wantRedacted: false},
		{policy: model.RecallPolicyScopedExplicit, cross: false, scope: model.ScopeGroup, explicit: false, confirmed: true, wantOK: false, wantRedacted: false},
		{policy: model.RecallPolicyScopedExplicit, cross: false, scope: model.ScopeGroup, explicit: true, confirmed: false, wantOK: false, wantRedacted: false},
		{policy: model.RecallPolicyScopedExplicit, cross: false, scope: model.ScopeGroup, explicit: true, confirmed: true, wantOK: false, wantRedacted: false},
		{policy: model.RecallPolicyScopedExplicit, cross: true, scope: model.ScopePrivate, explicit: false, confirmed: false, wantOK: false, wantRedacted: false},
		{policy: model.RecallPolicyScopedExplicit, cross: true, scope: model.ScopePrivate, explicit: false, confirmed: true, wantOK: false, wantRedacted: false},
		{policy: model.RecallPolicyScopedExplicit, cross: true, scope: model.ScopePrivate, explicit: true, confirmed: false, wantOK: false, wantRedacted: false},
		{policy: model.RecallPolicyScopedExplicit, cross: true, scope: model.ScopePrivate, explicit: true, confirmed: true, wantOK: false, wantRedacted: false},
		{policy: model.RecallPolicyScopedExplicit, cross: true, scope: model.ScopeGroup, explicit: false, confirmed: false, wantOK: false, wantRedacted: false},
		{policy: model.RecallPolicyScopedExplicit, cross: true, scope: model.ScopeGroup, explicit: false, confirmed: true, wantOK: false, wantRedacted: false},
		{policy: model.RecallPolicyScopedExplicit, cross: true, scope: model.ScopeGroup, explicit: true, confirmed: false, wantOK: false, wantRedacted: false},
		{policy: model.RecallPolicyScopedExplicit, cross: true, scope: model.ScopeGroup, explicit: true, confirmed: true, wantOK: false, wantRedacted: false},
		{policy: model.RecallPolicyAskFirst, cross: false, scope: model.ScopePrivate, explicit: false, confirmed: false, wantOK: true, wantRedacted: true},
		{policy: model.RecallPolicyAskFirst, cross: false, scope: model.ScopePrivate, explicit: false, confirmed: true, wantOK: true, wantRedacted: false},
		{policy: model.RecallPolicyAskFirst, cross: false, scope: model.ScopePrivate, explicit: true, confirmed: false, wantOK: true, wantRedacted: true},
		{policy: model.RecallPolicyAskFirst, cross: false, scope: model.ScopePrivate, explicit: true, confirmed: true, wantOK: true, wantRedacted: false},
		{policy: model.RecallPolicyAskFirst, cross: false, scope: model.ScopeGroup, explicit: false, confirmed: false, wantOK: true, wantRedacted: true},
		{policy: model.RecallPolicyAskFirst, cross: false, scope: model.ScopeGroup, explicit: false, confirmed: true, wantOK: true, wantRedacted: false},
		{policy: model.RecallPolicyAskFirst, cross: false, scope: model.ScopeGroup, explicit: true, confirmed: false, wantOK: true, wantRedacted: true},
		{policy: model.RecallPolicyAskFirst, cross: false, scope: model.ScopeGroup, explicit: true, confirmed: true, wantOK: true, wantRedacted: false},
		{policy: model.RecallPolicyAskFirst, cross: true, scope: model.ScopePrivate, explicit: false, confirmed: false, wantOK: false, wantRedacted: false},
		{policy: model.RecallPolicyAskFirst, cross: true, scope: model.ScopePrivate, explicit: false, confirmed: true, wantOK: false, wantRedacted: false},
		{policy: model.RecallPolicyAskFirst, cross: true, scope: model.ScopePrivate, explicit: true, confirmed: false, wantOK: false, wantRedacted: false},
		{policy: model.RecallPolicyAskFirst, cross: true, scope: model.ScopePrivate, explicit: true, confirmed: true, wantOK: false, wantRedacted: false},
		{policy: model.RecallPolicyAskFirst, cross: true, scope: model.ScopeGroup, explicit: false, confirmed: false, wantOK: false, wantRedacted: false},
		{policy: model.RecallPolicyAskFirst, cross: true, scope: model.ScopeGroup, explicit: false, confirmed: true, wantOK: false, wantRedacted: false},
		{policy: model.RecallPolicyAskFirst, cross: true, scope: model.ScopeGroup, explicit: true, confirmed: false, wantOK: false, wantRedacted: false},
		{policy: model.RecallPolicyAskFirst, cross: true, scope: model.ScopeGroup, explicit: true, confirmed: true, wantOK: false, wantRedacted: false},
	}
	for _, tt := range tests {
		source := "alice"
		if tt.cross {
			source = "bob"
		}
		item := model.RecallItem{
			ID:              "note-1",
			RelPath:         "semantic/user.md",
			Category:        model.CategorySemantic,
			Title:           "User likes tea",
			Body:            "secret body",
			SourceCharacter: source,
			RecallPolicy:    tt.policy,
			Lane:            "graph",
			Score:           0.9,
			TokenCount:      42,
			Tags:            []string{"public"},
			OccurredAt:      &occurred,
			DueAt:           &due,
			Status:          model.ProspectiveStatusOpen,
		}
		got, ok := FilterRecalledItem(principal, item, tt.scope, tt.explicit, tt.confirmed)
		label := "own"
		if tt.cross {
			label = "cross"
		}
		if ok != tt.wantOK {
			t.Errorf("FilterRecalledItem(policy=%s, origin=%s, scope=%s, explicit=%v, confirmed=%v) ok = %v, want %v",
				tt.policy, label, tt.scope, tt.explicit, tt.confirmed, ok, tt.wantOK)
			continue
		}
		switch {
		case !tt.wantOK:
			if !reflect.DeepEqual(got, model.RecallItem{}) {
				t.Errorf("rejected item = %#v, want zero", got)
			}
		case tt.wantRedacted:
			want := model.RecallItem{
				ID:              item.ID,
				RelPath:         item.RelPath,
				Category:        item.Category,
				Title:           item.Title,
				SourceCharacter: item.SourceCharacter,
				RecallPolicy:    item.RecallPolicy,
				Redacted:        true,
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("redacted item = %#v, want %#v", got, want)
			}
			if got.Body != "" || got.Tags != nil || got.Score != 0 || got.TokenCount != 0 || !got.Redacted {
				t.Errorf("redacted item must clear body/tags/score/token_count: %#v", got)
			}
			if got.Title != "User likes tea" {
				t.Errorf("redacted item title = %q, want %q", got.Title, "User likes tea")
			}
		default:
			if !reflect.DeepEqual(got, item) {
				t.Errorf("allowed item = %#v, want unchanged %#v", got, item)
			}
		}
	}
}

func TestFilterRecalledItemCrossReadRules(t *testing.T) {
	principal := model.Principal{
		Character: "alice",
		CrossRead: []model.CrossReadRule{
			{Character: "bob", AllowedTags: []string{"public", "shared"}},
			{Character: "charlie"},
		},
	}
	tests := []struct {
		name string
		item model.RecallItem
		want bool
	}{
		{
			name: "cross normal with allowed tag",
			item: model.RecallItem{SourceCharacter: "bob", RecallPolicy: model.RecallPolicyNormal, Tags: []string{"private", "shared"}},
			want: true,
		},
		{
			name: "cross normal without allowed tag",
			item: model.RecallItem{SourceCharacter: "bob", RecallPolicy: model.RecallPolicyNormal, Tags: []string{"private"}},
			want: false,
		},
		{
			name: "cross normal with empty tag rule",
			item: model.RecallItem{SourceCharacter: "charlie", RecallPolicy: model.RecallPolicyNormal, Tags: []string{"anything"}},
			want: true,
		},
		{
			name: "cross without rule",
			item: model.RecallItem{SourceCharacter: "dana", RecallPolicy: model.RecallPolicyNormal, Tags: []string{"public"}},
			want: false,
		},
		{
			name: "cross scoped implicit rejected",
			item: model.RecallItem{SourceCharacter: "charlie", RecallPolicy: model.RecallPolicyScopedImplicit},
			want: false,
		},
		{
			name: "cross scoped explicit rejected",
			item: model.RecallItem{SourceCharacter: "charlie", RecallPolicy: model.RecallPolicyScopedExplicit},
			want: false,
		},
		{
			name: "cross ask first rejected even confirmed",
			item: model.RecallItem{SourceCharacter: "charlie", RecallPolicy: model.RecallPolicyAskFirst},
			want: false,
		},
		{
			name: "empty source rejected fail closed",
			item: model.RecallItem{SourceCharacter: "", RecallPolicy: model.RecallPolicyNormal},
			want: false,
		},
		{
			name: "own empty policy defaults to normal",
			item: model.RecallItem{SourceCharacter: "alice", RecallPolicy: ""},
			want: true,
		},
		{
			name: "cross empty policy defaults to normal with allowed tag",
			item: model.RecallItem{SourceCharacter: "bob", RecallPolicy: "", Tags: []string{"public"}},
			want: true,
		},
		{
			name: "cross empty policy defaults to normal without allowed tag",
			item: model.RecallItem{SourceCharacter: "bob", RecallPolicy: "", Tags: []string{"private"}},
			want: false,
		},
		{
			name: "unknown policy rejected",
			item: model.RecallItem{SourceCharacter: "alice", RecallPolicy: model.RecallPolicy("bogus")},
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := FilterRecalledItem(principal, tt.item, model.ScopePrivate, true, true)
			if ok != tt.want {
				t.Fatalf("FilterRecalledItem() ok = %v, want %v", ok, tt.want)
			}
			if ok && !reflect.DeepEqual(got, tt.item) {
				t.Fatalf("FilterRecalledItem() = %#v, want unchanged %#v", got, tt.item)
			}
		})
	}
}
