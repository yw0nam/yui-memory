package main

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/yw0nam/yui-memory/internal/config"
	"github.com/yw0nam/yui-memory/internal/model"
	"github.com/yw0nam/yui-memory/internal/vault"
)

func TestOpenDependenciesWiresRecallConfig(t *testing.T) {
	t.Setenv(config.EnvVaultRoot, t.TempDir())
	t.Setenv(config.EnvDataDir, t.TempDir())
	t.Setenv(config.EnvAPIKeysJSON, `[{"key":"k","character":"alice"}]`)
	t.Setenv(config.EnvRemindWindow, "12h")
	t.Setenv(config.EnvProspectiveOverdueGrace, "0s")

	cfg, err := config.Load("")
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	deps, err := openDependencies(cfg)
	if err != nil {
		t.Fatalf("openDependencies: %v", err)
	}
	defer func() {
		if closeErr := deps.Close(); closeErr != nil {
			t.Errorf("deps.Close: %v", closeErr)
		}
	}()

	ctx := context.Background()
	principal := model.Principal{Character: "alice"}
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	justPast := now.Add(-time.Second)
	inWindow := now.Add(6 * time.Hour)
	outWindow := now.Add(18 * time.Hour)

	pastNote, err := deps.svc.CreateNote(ctx, principal, vault.CreateNoteRequest{
		Category: model.CategoryProspective,
		Title:    "Just Past",
		Body:     "One second overdue.",
		DueAt:    &justPast,
		Status:   model.ProspectiveStatusOpen,
	})
	if err != nil {
		t.Fatalf("CreateNote(past): %v", err)
	}
	inNote, err := deps.svc.CreateNote(ctx, principal, vault.CreateNoteRequest{
		Category: model.CategoryProspective,
		Title:    "Within 12h Window",
		Body:     "Due in six hours.",
		DueAt:    &inWindow,
		Status:   model.ProspectiveStatusOpen,
	})
	if err != nil {
		t.Fatalf("CreateNote(in): %v", err)
	}
	outNote, err := deps.svc.CreateNote(ctx, principal, vault.CreateNoteRequest{
		Category: model.CategoryProspective,
		Title:    "Outside 12h Window",
		Body:     "Due in eighteen hours.",
		DueAt:    &outWindow,
		Status:   model.ProspectiveStatusOpen,
	})
	if err != nil {
		t.Fatalf("CreateNote(out): %v", err)
	}

	res, err := deps.svc.Recall(ctx, principal, model.RecallQuery{
		Query: "",
		Now:   now,
	})
	if err != nil {
		t.Fatalf("Recall: %v", err)
	}
	got := make(map[string]bool, len(res.Items))
	for _, item := range res.Items {
		got[item.ID] = true
	}
	if !got[inNote.Frontmatter.ID] {
		t.Errorf("expected note %s within 12h remind_window", inNote.Frontmatter.ID)
	}
	if got[pastNote.Frontmatter.ID] {
		t.Errorf("expected 1s overdue note %s excluded when prospective_overdue_grace=0s", pastNote.Frontmatter.ID)
	}
	if got[outNote.Frontmatter.ID] {
		t.Errorf("expected 18h future note %s excluded when remind_window=12h", outNote.Frontmatter.ID)
	}
}

func TestRunPrintsVersion(t *testing.T) {
	var out strings.Builder
	if err := run([]string{"--version"}, &out); err != nil {
		t.Fatalf("run(--version): %v", err)
	}
	if got, want := out.String(), "yui-memory dev\n"; got != want {
		t.Errorf("run(--version) printed %q, want %q", got, want)
	}
}

func TestRunRejectsStrayArgument(t *testing.T) {
	err := run([]string{"serve", "serve", "--config", "config.yaml"}, io.Discard)
	if err == nil || err.Error() != `unexpected argument "serve"` {
		t.Errorf("run(serve serve --config ...) error = %v, want unexpected argument \"serve\"", err)
	}
}
