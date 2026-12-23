package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	_ "time/tzdata"

	"github.com/yw0nam/yui-memory/internal/config"
	"github.com/yw0nam/yui-memory/internal/dream"
	"github.com/yw0nam/yui-memory/internal/embed"
	"github.com/yw0nam/yui-memory/internal/index"
	"github.com/yw0nam/yui-memory/internal/rerank"
	"github.com/yw0nam/yui-memory/internal/service"
	"github.com/yw0nam/yui-memory/internal/vault"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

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
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "yui-memory: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string, out io.Writer) error {
	command := "serve"
	rest := args
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		command = args[0]
		rest = args[1:]
	}
	if len(args) == 1 && args[0] == "--version" {
		_, err := fmt.Fprintf(out, "yui-memory %s\n", version)
		return err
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
	if flags.NArg() > 0 {
		return nil, fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	return config.Load(*configPath)
}

func openDependencies(cfg *config.Config) (*dependencies, error) {
	v, err := vault.NewStoreWithLocation(cfg.VaultRoot, cfg.DefaultLocation())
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
		Embedder:        embedder,
		Reranker:        reranker,
		RemindWindow:    cfg.RemindWindowDuration(),
		OverdueGrace:    cfg.OverdueGraceDuration(),
		OverdueGraceSet: true,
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
