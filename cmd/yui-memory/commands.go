package main

import (
	"context"
	"fmt"
	"os"

	"github.com/yw0nam/yui-memory/internal/model"
)

func runReindex(args []string) error {
	cfg, err := loadConfig(args)
	if err != nil {
		return err
	}
	deps, err := openDependencies(cfg)
	if err != nil {
		return err
	}
	ctx := context.Background()
	results, err := deps.svc.RebuildAll(ctx, deps.characters)
	var opErr error
	if err != nil {
		opErr = err
	} else {
		for _, result := range results {
			fmt.Fprintf(os.Stdout, "%s: %d notes\n", result.Character, result.RebuiltNotes)
		}
	}
	closeErr := deps.Close()
	if opErr != nil {
		return opErr
	}
	return closeErr
}

func runDream(args []string) error {
	cfg, err := loadConfig(args)
	if err != nil {
		return err
	}
	deps, err := openDependencies(cfg)
	if err != nil {
		return err
	}
	ctx := context.Background()
	var opErr error
	for _, character := range deps.characters {
		if err := deps.vault.EnsureCharacter(character); err != nil {
			opErr = err
			break
		}
		report, err := deps.svc.RunDream(ctx, model.Principal{Character: character})
		if err != nil {
			opErr = err
			break
		}
		fmt.Fprintf(os.Stdout, "%s: %s (scanned=%d stale=%d duplicates=%d)\n",
			report.Character, report.DreamRelPath, report.ScannedNotes, report.StaleCount, report.DuplicateGroups)
	}
	closeErr := deps.Close()
	if opErr != nil {
		return opErr
	}
	return closeErr
}
