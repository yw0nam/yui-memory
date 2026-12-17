package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/yw0nam/yui-memory/internal/config"
	"github.com/yw0nam/yui-memory/internal/dream"
	"github.com/yw0nam/yui-memory/internal/embed"
	"github.com/yw0nam/yui-memory/internal/httpapi"
	"github.com/yw0nam/yui-memory/internal/index"
	"github.com/yw0nam/yui-memory/internal/mcpapi"
	"github.com/yw0nam/yui-memory/internal/model"
	"github.com/yw0nam/yui-memory/internal/policy"
	"github.com/yw0nam/yui-memory/internal/rerank"
	"github.com/yw0nam/yui-memory/internal/service"
	"github.com/yw0nam/yui-memory/internal/vault"
	"github.com/yw0nam/yui-memory/internal/watcher"
)

type dependencies struct {
	vault      *vault.Store
	index      *index.Store
	svc        *service.Service
	characters []string
}

func (d *dependencies) Close() error {
	if d.index == nil {
		return nil
	}
	return d.index.Close()
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "yui-memory: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	command := "serve"
	rest := args
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		command = args[0]
		rest = args[1:]
	}
	switch command {
	case "serve":
		return runServe(rest)
	case "reindex":
		return runReindex(rest)
	case "dream":
		return runDream(rest)
	default:
		return fmt.Errorf("unknown command %q (want serve, reindex, or dream)", command)
	}
}

func loadConfig(args []string) (*config.Config, error) {
	flags := flag.NewFlagSet("yui-memory", flag.ContinueOnError)
	configPath := flags.String("config", "", "path to YAML config file")
	if err := flags.Parse(args); err != nil {
		return nil, err
	}
	return config.Load(*configPath)
}

func openDependencies(cfg *config.Config) (*dependencies, error) {
	v, err := vault.NewStore(cfg.VaultRoot)
	if err != nil {
		return nil, err
	}
	var embedder index.Embedder
	if cfg.Embed.BaseURL != "" {
		embedder = embed.NewClient(embed.Config{
			BaseURL: cfg.Embed.BaseURL,
			APIKey:  cfg.Embed.APIKey,
			Model:   cfg.Embed.Model,
			Dim:     cfg.Embed.Dim,
		})
	}
	var reranker index.Reranker
	if cfg.Rerank.BaseURL != "" {
		reranker = rerank.NewClient(rerank.Config{
			BaseURL: cfg.Rerank.BaseURL,
			APIKey:  cfg.Rerank.APIKey,
			Model:   cfg.Rerank.Model,
		})
	}
	idx, err := index.Open(filepath.Join(cfg.DataDir, "index.db"), index.Options{
		Embedder: embedder,
		Reranker: reranker,
	})
	if err != nil {
		return nil, err
	}
	svc := service.New(v, idx, dream.NewRunner(v))
	return &dependencies{
		vault:      v,
		index:      idx,
		svc:        svc,
		characters: cfg.Characters(),
	}, nil
}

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

func runServe(args []string) error {
	cfg, err := loadConfig(args)
	if err != nil {
		return err
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	deps, err := openDependencies(cfg)
	if err != nil {
		return err
	}
	results, err := deps.svc.RebuildAll(ctx, deps.characters)
	if err != nil {
		_ = deps.Close()
		return err
	}
	for _, result := range results {
		logger.Info("startup_rebuild", "character", result.Character, "rebuilt_notes", result.RebuiltNotes)
	}

	watch, err := watcher.New(cfg.VaultRoot, watcher.Options{})
	if err != nil {
		_ = deps.Close()
		return err
	}
	watchCtx, cancelWatch := context.WithCancel(ctx)
	defer cancelWatch()
	watchDone := make(chan struct{})
	go func() {
		defer close(watchDone)
		if err := watch.Run(watchCtx); err != nil && !errors.Is(err, context.Canceled) {
			logger.Error("watcher stopped", "error", err.Error())
		}
	}()
	consumeDone := make(chan struct{})
	go func() {
		defer close(consumeDone)
		for {
			select {
			case <-watchCtx.Done():
				return
			case event, ok := <-watch.Events():
				if !ok {
					return
				}
				if err := deps.svc.SyncEventPaths(watchCtx, event.Paths); err != nil && !errors.Is(err, context.Canceled) {
					logger.Warn("watcher sync failed", "error", err.Error())
				}
			}
		}
	}()

	auth := policy.NewAuthenticator(cfg.APIKeys)
	handler := httpapi.NewServer(deps.svc, auth, mcpapi.NewHandler(deps.svc), logger)
	server := &http.Server{
		Addr:              cfg.Addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	serveErr := make(chan error, 1)
	go func() {
		serveErr <- server.ListenAndServe()
	}()

	var runErr error
	serverReturned := false
	select {
	case <-ctx.Done():
	case err := <-serveErr:
		serverReturned = true
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			runErr = fmt.Errorf("http server: %w", err)
		}
	}
	if !serverReturned {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		shutdownErr := server.Shutdown(shutdownCtx)
		cancel()
		if shutdownErr != nil {
			if runErr == nil {
				runErr = fmt.Errorf("http shutdown: %w", shutdownErr)
			}
			if closeErr := server.Close(); closeErr != nil && runErr == nil {
				runErr = fmt.Errorf("http close: %w", closeErr)
			}
		}
		if err := <-serveErr; err != nil && !errors.Is(err, http.ErrServerClosed) && runErr == nil {
			runErr = fmt.Errorf("http server: %w", err)
		}
	}
	cancelWatch()
	if err := watch.Close(); err != nil && runErr == nil {
		runErr = err
	}
	<-watchDone
	<-consumeDone
	if err := deps.Close(); err != nil && runErr == nil {
		runErr = err
	}
	return runErr
}
