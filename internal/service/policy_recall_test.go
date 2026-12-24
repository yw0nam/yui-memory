package service

import (
	"context"
	"errors"
	"testing"

	"github.com/yw0nam/yui-memory/internal/model"
	"github.com/yw0nam/yui-memory/internal/vault"
)

func TestReadNoteAppliesOwnAndCrossReadPolicy(t *testing.T) {
	ctx := context.Background()
	stack := newTestStack(t, nil)
	alice := model.Principal{Character: "alice"}

	ownNormal, err := stack.svc.CreateNote(ctx, alice, vault.CreateNoteRequest{
		Category: model.CategorySemantic,
		RelPath:  "semantic/own-normal.md",
		Title:    "Own Normal",
		Body:     "own normal body",
	})
	if err != nil {
		t.Fatalf("CreateNote(own normal): %v", err)
	}
	ownAsk, err := stack.svc.CreateNote(ctx, alice, vault.CreateNoteRequest{
		Category:     model.CategorySemantic,
		RelPath:      "semantic/own-ask.md",
		Title:        "Own Ask",
		Body:         "own ask secret",
		RecallPolicy: model.RecallPolicyAskFirst,
	})
	if err != nil {
		t.Fatalf("CreateNote(own ask): %v", err)
	}

	if err := stack.vault.EnsureCharacter("bob"); err != nil {
		t.Fatalf("EnsureCharacter(bob): %v", err)
	}
	bobNormal, err := stack.vault.CreateNote("bob", vault.CreateNoteRequest{
		Category: model.CategorySemantic,
		RelPath:  "semantic/cross-normal.md",
		Title:    "Cross Normal",
		Body:     "cross normal body",
		Tags:     []string{"shared"},
	})
	if err != nil {
		t.Fatalf("CreateNote(cross normal): %v", err)
	}
	bobPrivate, err := stack.vault.CreateNote("bob", vault.CreateNoteRequest{
		Category: model.CategorySemantic,
		RelPath:  "semantic/cross-private.md",
		Title:    "Cross Private",
		Body:     "cross private body",
		Tags:     []string{"private"},
	})
	if err != nil {
		t.Fatalf("CreateNote(cross private): %v", err)
	}
	bobScoped, err := stack.vault.CreateNote("bob", vault.CreateNoteRequest{
		Category:     model.CategorySemantic,
		RelPath:      "semantic/cross-scoped.md",
		Title:        "Cross Scoped",
		Body:         "cross scoped body",
		Tags:         []string{"shared"},
		RecallPolicy: model.RecallPolicyScopedImplicit,
	})
	if err != nil {
		t.Fatalf("CreateNote(cross scoped): %v", err)
	}
	bobAsk, err := stack.vault.CreateNote("bob", vault.CreateNoteRequest{
		Category:     model.CategorySemantic,
		RelPath:      "semantic/cross-ask.md",
		Title:        "Cross Ask",
		Body:         "cross ask body",
		Tags:         []string{"shared"},
		RecallPolicy: model.RecallPolicyAskFirst,
	})
	if err != nil {
		t.Fatalf("CreateNote(cross ask): %v", err)
	}
	bobCore, err := stack.vault.CreateNote("bob", vault.CreateNoteRequest{
		Category: model.CategoryCore,
		RelPath:  "core/PINNED.md",
		Title:    "Cross Core",
		Body:     "cross core body",
		Tags:     []string{"shared"},
	})
	if err != nil {
		t.Fatalf("CreateNote(cross core): %v", err)
	}
	bobDreams, err := stack.vault.CreateNote("bob", vault.CreateNoteRequest{
		Category: model.CategoryDreams,
		RelPath:  "dreams/2026-12-16.md",
		Title:    "Cross Dream",
		Body:     "cross dream body",
		Tags:     []string{"shared"},
	})
	if err != nil {
		t.Fatalf("CreateNote(cross dreams): %v", err)
	}
	bobSoft, err := stack.vault.CreateNote("bob", vault.CreateNoteRequest{
		Category: model.CategorySemantic,
		RelPath:  "semantic/cross-soft.md",
		Title:    "Cross Soft",
		Body:     "cross soft body",
		Tags:     []string{"shared"},
	})
	if err != nil {
		t.Fatalf("CreateNote(cross soft): %v", err)
	}
	if _, err := stack.vault.DeleteNote("bob", bobSoft.RelPath, false); err != nil {
		t.Fatalf("DeleteNote(cross soft): %v", err)
	}
	if _, err := stack.svc.RebuildCharacter(ctx, "bob"); err != nil {
		t.Fatalf("RebuildCharacter(bob): %v", err)
	}

	principal := model.Principal{
		Character: "alice",
		CrossRead: []model.CrossReadRule{{Character: "bob", AllowedTags: []string{"shared"}}},
	}

	normal, err := stack.svc.ReadNote(ctx, principal, ownNormal.Frontmatter.ID, "", false)
	if err != nil {
		t.Fatalf("ReadNote(own normal): %v", err)
	}
	if normal.Body != "own normal body" {
		t.Errorf("own normal Body = %q, want own normal body", normal.Body)
	}
	byPath, err := stack.svc.ReadNote(ctx, principal, "semantic/own-normal.md", "", false)
	if err != nil {
		t.Fatalf("ReadNote(by path): %v", err)
	}
	if byPath.Frontmatter.ID != ownNormal.Frontmatter.ID {
		t.Errorf("ReadNote(by path) ID = %q, want %q", byPath.Frontmatter.ID, ownNormal.Frontmatter.ID)
	}

	redacted, err := stack.svc.ReadNote(ctx, principal, ownAsk.Frontmatter.ID, "", false)
	if err != nil {
		t.Fatalf("ReadNote(own ask unconfirmed): %v", err)
	}
	if redacted.Body != "" || redacted.Frontmatter.ID != ownAsk.Frontmatter.ID || redacted.Frontmatter.Title != "Own Ask" {
		t.Errorf("redacted own ask = %+v, want empty body with metadata", redacted)
	}
	confirmed, err := stack.svc.ReadNote(ctx, principal, ownAsk.Frontmatter.ID, "", true)
	if err != nil {
		t.Fatalf("ReadNote(own ask confirmed): %v", err)
	}
	if confirmed.Body != "own ask secret" {
		t.Errorf("confirmed own ask Body = %q, want own ask secret", confirmed.Body)
	}

	cross, err := stack.svc.ReadNote(ctx, principal, bobNormal.Frontmatter.ID, "bob", false)
	if err != nil {
		t.Fatalf("ReadNote(cross normal): %v", err)
	}
	if cross.Body != "cross normal body" || cross.Character != "bob" {
		t.Errorf("cross normal = %+v, want bob cross normal body", cross)
	}
	for _, tc := range []struct {
		name      string
		id        string
		character string
		confirm   bool
	}{
		{name: "disallowed tag", id: bobPrivate.Frontmatter.ID, character: "bob"},
		{name: "scoped cross", id: bobScoped.Frontmatter.ID, character: "bob", confirm: true},
		{name: "ask_first cross", id: bobAsk.Frontmatter.ID, character: "bob", confirm: true},
		{name: "no cross rule", id: bobNormal.Frontmatter.ID, character: "charlie", confirm: true},
	} {
		_, err := stack.svc.ReadNote(ctx, principal, tc.id, tc.character, tc.confirm)
		if !errors.Is(err, model.ErrForbidden) {
			t.Errorf("%s: error = %v, want ErrForbidden", tc.name, err)
		}
	}
	if _, err := stack.svc.ReadNote(ctx, principal, bobSoft.Frontmatter.ID, "bob", true); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("soft-deleted cross read error = %v, want ErrNotFound", err)
	}
	for _, tc := range []struct {
		name string
		id   string
	}{
		{name: "core cross", id: bobCore.Frontmatter.ID},
		{name: "dreams cross", id: bobDreams.Frontmatter.ID},
	} {
		if _, err := stack.svc.ReadNote(ctx, principal, tc.id, "bob", true); !errors.Is(err, model.ErrForbidden) {
			t.Errorf("%s read error = %v, want ErrForbidden", tc.name, err)
		}
	}
	if _, err := stack.svc.ReadNote(ctx, principal, "missing-id", "", false); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("ReadNote(missing) error = %v, want ErrNotFound", err)
	}
}

func TestRecallAppliesPrincipalAndCrossReadPolicy(t *testing.T) {
	ctx := context.Background()
	stack := newTestStack(t, nil)
	if err := stack.vault.EnsureCharacter("bob"); err != nil {
		t.Fatalf("EnsureCharacter(bob): %v", err)
	}
	shared, err := stack.vault.CreateNote("bob", vault.CreateNoteRequest{
		Category: model.CategorySemantic,
		RelPath:  "semantic/shared.md",
		Title:    "Shared Cross",
		Body:     "crosstoken shared body",
		Tags:     []string{"shared"},
	})
	if err != nil {
		t.Fatalf("CreateNote(shared): %v", err)
	}
	if _, err := stack.vault.CreateNote("bob", vault.CreateNoteRequest{
		Category:     model.CategorySemantic,
		RelPath:      "semantic/hidden.md",
		Title:        "Hidden Cross",
		Body:         "scopedtoken hidden body",
		Tags:         []string{"shared"},
		RecallPolicy: model.RecallPolicyScopedImplicit,
	}); err != nil {
		t.Fatalf("CreateNote(hidden): %v", err)
	}
	if _, err := stack.vault.CreateNote("bob", vault.CreateNoteRequest{
		Category: model.CategoryCore,
		RelPath:  "core/PINNED.md",
		Title:    "Pinned Cross",
		Body:     "pinnedtoken core body",
		Tags:     []string{"shared"},
	}); err != nil {
		t.Fatalf("CreateNote(pinned): %v", err)
	}
	if _, err := stack.svc.RebuildCharacter(ctx, "bob"); err != nil {
		t.Fatalf("RebuildCharacter: %v", err)
	}
	principal := model.Principal{
		Character: "alice",
		CrossRead: []model.CrossReadRule{{Character: "bob", AllowedTags: []string{"shared"}}},
	}

	res, err := stack.svc.Recall(ctx, principal, model.RecallQuery{Query: "crosstoken", Scope: model.ScopePrivate})
	if err != nil {
		t.Fatalf("Recall(no cross): %v", err)
	}
	if len(res.Items) != 0 {
		t.Errorf("Recall(no cross) items = %+v, want none", res.Items)
	}
	res, err = stack.svc.Recall(ctx, principal, model.RecallQuery{Query: "crosstoken", Scope: model.ScopePrivate, IncludeCrossRead: true})
	if err != nil {
		t.Fatalf("Recall(cross): %v", err)
	}
	if len(res.Items) != 1 || res.Items[0].ID != shared.Frontmatter.ID || res.Items[0].SourceCharacter != "bob" {
		t.Errorf("Recall(cross) items = %+v, want shared bob item", res.Items)
	}
	res, err = stack.svc.Recall(ctx, principal, model.RecallQuery{Query: "scopedtoken", Scope: model.ScopePrivate, IncludeCrossRead: true})
	if err != nil {
		t.Fatalf("Recall(scoped cross): %v", err)
	}
	if len(res.Items) != 0 {
		t.Errorf("Recall(scoped cross) items = %+v, want scoped stripped", res.Items)
	}
	res, err = stack.svc.Recall(ctx, principal, model.RecallQuery{Query: "pinnedtoken", Scope: model.ScopePrivate, IncludeCrossRead: true})
	if err != nil {
		t.Fatalf("Recall(core cross): %v", err)
	}
	if len(res.Items) != 0 {
		t.Errorf("Recall(core cross) items = %+v, want core stripped", res.Items)
	}
}

func TestRecallWithoutIndexReturnsError(t *testing.T) {
	stack := newTestStack(t, nil)
	svc := New(stack.vault, nil, nil)
	_, err := svc.Recall(context.Background(), model.Principal{Character: "alice"}, model.RecallQuery{Query: "x"})
	if !errors.Is(err, ErrIndexUnavailable) {
		t.Errorf("Recall without index error = %v, want ErrIndexUnavailable", err)
	}
}
