package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/yw0nam/yui-memory/internal/config"
	"github.com/yw0nam/yui-memory/internal/httpapi"
	"github.com/yw0nam/yui-memory/internal/mcpapi"
	"github.com/yw0nam/yui-memory/internal/model"
	"github.com/yw0nam/yui-memory/internal/policy"
	"github.com/yw0nam/yui-memory/internal/service"
	"github.com/yw0nam/yui-memory/internal/watcher"
)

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
	if err := rebuildAtStartup(ctx, deps, logger); err != nil {
		_ = deps.Close()
		return err
	}

	watch, err := watcher.New(cfg.VaultRoot, watcher.Options{})
	if err != nil {
		_ = deps.Close()
		return err
	}
	watchCtx, cancelWatch := context.WithCancel(ctx)
	defer cancelWatch()
	watchDone := runWatchLoop(watchCtx, watch, logger)
	consumeDone := runWatchConsumer(watchCtx, watch, deps.svc, logger)
	dreamDone := runDailyDream(watchCtx, deps, logger)

	server := newHTTPServer(cfg, deps.svc, logger)
	serveErr := make(chan error, 1)
	go func() {
		serveErr <- server.ListenAndServe()
	}()

	runErr := waitForServer(ctx, server, serveErr)
	cancelWatch()
	if err := watch.Close(); err != nil && runErr == nil {
		runErr = err
	}
	<-watchDone
	<-consumeDone
	<-dreamDone
	if err := deps.Close(); err != nil && runErr == nil {
		runErr = err
	}
	return runErr
}

func rebuildAtStartup(ctx context.Context, deps *dependencies, logger *slog.Logger) error {
	results, err := deps.svc.RebuildAll(ctx, deps.characters)
	if err != nil {
		return err
	}
	for _, result := range results {
		logger.Info("startup_rebuild", "character", result.Character, "rebuilt_notes", result.RebuiltNotes)
	}
	return nil
}

func runWatchLoop(ctx context.Context, watch *watcher.Watcher, logger *slog.Logger) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := watch.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
			logger.Error("watcher stopped", "error", err.Error())
		}
	}()
	return done
}

func runWatchConsumer(ctx context.Context, watch *watcher.Watcher, svc *service.Service, logger *slog.Logger) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		consumeWatchEvents(ctx, watch, svc, logger)
	}()
	return done
}

func runDailyDream(ctx context.Context, deps *dependencies, logger *slog.Logger) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		deps.svc.RunDreamEvery(ctx, 24*time.Hour, deps.characters, func(character string, report model.DreamReport, err error) {
			if err != nil {
				if !errors.Is(err, context.Canceled) {
					logger.Error("daily dream failed", "character", character, "error", err.Error())
				}
				return
			}
			logger.Info("daily_dream", "character", character, "report", report.DreamRelPath,
				"stale", report.StaleCount, "duplicates", report.DuplicateGroups, "invalid_frontmatter", report.InvalidFrontmatterCount)
		})
	}()
	return done
}

func consumeWatchEvents(ctx context.Context, watch *watcher.Watcher, svc *service.Service, logger *slog.Logger) {
	for {
		select {
		case <-ctx.Done():
			return
		case event, ok := <-watch.Events():
			if !ok {
				return
			}
			if err := svc.SyncEventPaths(ctx, event.Paths); err != nil && !errors.Is(err, context.Canceled) {
				logger.Warn("watcher sync failed", "error", err.Error())
			}
		}
	}
}

func newHTTPServer(cfg *config.Config, svc *service.Service, logger *slog.Logger) *http.Server {
	auth := policy.NewAuthenticator(cfg.APIKeys)
	handler := httpapi.NewServer(svc, auth, mcpapi.NewHandler(svc, version), logger)
	return &http.Server{
		Addr:              cfg.Addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
}

func waitForServer(ctx context.Context, server *http.Server, serveErr <-chan error) error {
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
	if serverReturned {
		return runErr
	}
	shutdownErr := shutdownServer(server)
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
	return runErr
}

func shutdownServer(server *http.Server) error {
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return server.Shutdown(shutdownCtx)
}
