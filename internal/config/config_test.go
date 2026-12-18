package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yw0nam/yui-memory/internal/model"
)

var testEnvNames = []string{
	"YUI_MEMORY_ADDR",
	"YUI_MEMORY_VAULT_ROOT",
	"YUI_MEMORY_DATA_DIR",
	"YUI_MEMORY_CONFIG",
	"YUI_MEMORY_API_KEYS_JSON",
	"YUI_MEMORY_EMBED_BASE_URL",
	"YUI_MEMORY_EMBED_API_KEY",
	"YUI_MEMORY_EMBED_MODEL",
	"YUI_MEMORY_EMBED_DIM",
	"YUI_MEMORY_RERANK_BASE_URL",
	"YUI_MEMORY_RERANK_API_KEY",
	"YUI_MEMORY_RERANK_MODEL",
	"YUI_MEMORY_REMIND_WINDOW",
	"YUI_MEMORY_PROSPECTIVE_OVERDUE_GRACE",
	"YUI_MEMORY_DEFAULT_TIMEZONE",
}

func clearEnv(t *testing.T) {
	t.Helper()
	for _, name := range testEnvNames {
		t.Setenv(name, "")
	}
}

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

func TestLoadParsesYAML(t *testing.T) {
	clearEnv(t)
	path := writeConfig(t, `
addr: "127.0.0.1:9000"
vault_root: "/srv/vault"
data_dir: "/srv/data"
api_keys:
  - key: "key-alice"
    character: "alice"
    cross_read:
      - character: "bob"
        allowed_tags: ["public", "shared"]
embed:
  base_url: "http://embed.local"
  api_key: "embed-secret"
  model: "bge-m3"
  dim: 1024
rerank:
  base_url: "http://rerank.local"
  api_key: "rerank-secret"
  model: "bge-reranker"
`)

	got, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	want := &Config{
		Addr:      "127.0.0.1:9000",
		VaultRoot: "/srv/vault",
		DataDir:   "/srv/data",
		APIKeys: []model.APIKeyBinding{
			{
				Key:       "key-alice",
				Character: "alice",
				CrossRead: []model.CrossReadRule{
					{Character: "bob", AllowedTags: []string{"public", "shared"}},
				},
			},
		},
		Embed: EmbedConfig{
			BaseURL: "http://embed.local",
			APIKey:  "embed-secret",
			Model:   "bge-m3",
			Dim:     1024,
		},
		Rerank: RerankConfig{
			BaseURL: "http://rerank.local",
			APIKey:  "rerank-secret",
			Model:   "bge-reranker",
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Load() = %#v, want %#v", got, want)
	}
}

func TestLoadDefaultsAddr(t *testing.T) {
	clearEnv(t)
	path := writeConfig(t, `
vault_root: "/srv/vault"
data_dir: "/srv/data"
api_keys:
  - key: "k"
    character: "alice"
`)
	got, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if got.Addr != ":8090" {
		t.Fatalf("Addr = %q, want %q", got.Addr, ":8090")
	}
}

func TestLoadEnvOverridesYAML(t *testing.T) {
	clearEnv(t)
	path := writeConfig(t, `
addr: ":1111"
vault_root: "/yaml/vault"
data_dir: "/yaml/data"
api_keys:
  - key: "yaml-key"
    character: "alice"
embed:
  dim: 64
`)
	t.Setenv("YUI_MEMORY_ADDR", ":7777")
	t.Setenv("YUI_MEMORY_VAULT_ROOT", "/env/vault")
	t.Setenv("YUI_MEMORY_DATA_DIR", "/env/data")
	t.Setenv("YUI_MEMORY_API_KEYS_JSON", `[{"key":"env-key","character":"charlie","cross_read":[{"character":"dana","allowed_tags":["a","b"]}]}]`)
	t.Setenv("YUI_MEMORY_EMBED_BASE_URL", "http://embed.env")
	t.Setenv("YUI_MEMORY_EMBED_API_KEY", "embed-env-secret")
	t.Setenv("YUI_MEMORY_EMBED_MODEL", "embed-model")
	t.Setenv("YUI_MEMORY_EMBED_DIM", "384")
	t.Setenv("YUI_MEMORY_RERANK_BASE_URL", "http://rerank.env")
	t.Setenv("YUI_MEMORY_RERANK_API_KEY", "rerank-env-secret")
	t.Setenv("YUI_MEMORY_RERANK_MODEL", "rerank-model")

	got, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	want := &Config{
		Addr:      ":7777",
		VaultRoot: "/env/vault",
		DataDir:   "/env/data",
		APIKeys: []model.APIKeyBinding{
			{
				Key:       "env-key",
				Character: "charlie",
				CrossRead: []model.CrossReadRule{
					{Character: "dana", AllowedTags: []string{"a", "b"}},
				},
			},
		},
		Embed: EmbedConfig{
			BaseURL: "http://embed.env",
			APIKey:  "embed-env-secret",
			Model:   "embed-model",
			Dim:     384,
		},
		Rerank: RerankConfig{
			BaseURL: "http://rerank.env",
			APIKey:  "rerank-env-secret",
			Model:   "rerank-model",
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Load() = %#v, want %#v", got, want)
	}
}

func TestLoadUsesConfigEnvPath(t *testing.T) {
	clearEnv(t)
	path := writeConfig(t, `
vault_root: "/srv/vault"
data_dir: "/srv/data"
api_keys:
  - key: "k"
    character: "alice"
`)
	t.Setenv("YUI_MEMORY_CONFIG", path)
	got, err := Load("")
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if got.VaultRoot != "/srv/vault" {
		t.Fatalf("VaultRoot = %q, want %q", got.VaultRoot, "/srv/vault")
	}
}

func TestLoadEnvOnly(t *testing.T) {
	clearEnv(t)
	t.Setenv("YUI_MEMORY_VAULT_ROOT", "/env/vault")
	t.Setenv("YUI_MEMORY_DATA_DIR", "/env/data")
	t.Setenv("YUI_MEMORY_API_KEYS_JSON", `[{"key":"env-key","character":"alice"}]`)
	got, err := Load("")
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if got.Addr != ":8090" || got.VaultRoot != "/env/vault" || got.DataDir != "/env/data" {
		t.Fatalf("Load() = %#v", got)
	}
	if len(got.APIKeys) != 1 || got.APIKeys[0].Key != "env-key" || got.APIKeys[0].Character != "alice" {
		t.Fatalf("APIKeys = %#v", got.APIKeys)
	}
}

func TestLoadValidationErrors(t *testing.T) {
	const validKeys = `
api_keys:
  - key: "valid-key"
    character: "alice"
`
	tests := []struct {
		name      string
		yaml      string
		env       map[string]string
		wantErr   string
		forbidden string
	}{
		{
			name:    "missing vault_root",
			yaml:    "data_dir: /data\n" + validKeys,
			wantErr: "vault_root",
		},
		{
			name:    "missing data_dir",
			yaml:    "vault_root: /vault\n" + validKeys,
			wantErr: "data_dir",
		},
		{
			name:    "no api keys",
			yaml:    "vault_root: /vault\ndata_dir: /data\n",
			wantErr: "api_keys",
		},
		{
			name:    "empty key",
			yaml:    "vault_root: /vault\ndata_dir: /data\napi_keys:\n  - key: \"\"\n    character: alice\n",
			wantErr: "api_keys[0].key",
		},
		{
			name:    "empty character",
			yaml:    "vault_root: /vault\ndata_dir: /data\napi_keys:\n  - key: \"secret\"\n    character: \"\"\n",
			wantErr: "api_keys[0].character",
		},
		{
			name:      "duplicate key",
			yaml:      "vault_root: /vault\ndata_dir: /data\napi_keys:\n  - key: \"dup-secret-key\"\n    character: alice\n  - key: \"dup-secret-key\"\n    character: bob\n",
			wantErr:   "duplicate api key",
			forbidden: "dup-secret-key",
		},
		{
			name:    "empty cross read character",
			yaml:    "vault_root: /vault\ndata_dir: /data\napi_keys:\n  - key: \"k\"\n    character: alice\n    cross_read:\n      - character: \"\"\n",
			wantErr: "cross_read[0].character",
		},
		{
			name:    "negative embed dim",
			yaml:    "vault_root: /vault\ndata_dir: /data\nembed:\n  dim: -1\n" + validKeys,
			wantErr: "embed.dim",
		},
		{
			name:    "invalid yaml",
			yaml:    "vault_root: [",
			wantErr: "yaml",
		},
		{
			name:      "malformed api keys json",
			yaml:      "vault_root: /vault\ndata_dir: /data\n",
			env:       map[string]string{"YUI_MEMORY_API_KEYS_JSON": `[{"key":"json-secret-key"`},
			wantErr:   "YUI_MEMORY_API_KEYS_JSON",
			forbidden: "json-secret-key",
		},
		{
			name:    "invalid embed dim env",
			yaml:    "vault_root: /vault\ndata_dir: /data\n" + validKeys,
			env:     map[string]string{"YUI_MEMORY_EMBED_DIM": "abc"},
			wantErr: "YUI_MEMORY_EMBED_DIM",
		},
		{
			name:    "negative embed dim env",
			yaml:    "vault_root: /vault\ndata_dir: /data\n" + validKeys,
			env:     map[string]string{"YUI_MEMORY_EMBED_DIM": "-5"},
			wantErr: "embed.dim",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearEnv(t)
			for k, v := range tt.env {
				t.Setenv(k, v)
			}
			path := writeConfig(t, tt.yaml)
			_, err := Load(path)
			if err == nil {
				t.Fatal("Load() error = nil, want error")
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("Load() error = %q, want substring %q", err.Error(), tt.wantErr)
			}
			if !errors.Is(err, ErrInvalidConfig) {
				t.Fatalf("Load() error = %v, want errors.Is ErrInvalidConfig", err)
			}
			if tt.forbidden != "" && strings.Contains(err.Error(), tt.forbidden) {
				t.Fatalf("Load() error leaked secret: %q", err.Error())
			}
		})
	}
}

func TestLoadMissingFile(t *testing.T) {
	clearEnv(t)
	_, err := Load(filepath.Join(t.TempDir(), "missing.yaml"))
	if err == nil {
		t.Fatal("Load() error = nil, want error")
	}
	if !strings.Contains(err.Error(), "read") {
		t.Fatalf("Load() error = %q, want read error", err.Error())
	}
}

func TestLoadWrongTypedSecretDoesNotLeak(t *testing.T) {
	clearEnv(t)
	path := writeConfig(t, `
vault_root: /vault
data_dir: /data
api_keys: "sk-secret"
`)
	_, err := Load(path)
	if err == nil {
		t.Fatal("Load() error = nil, want error")
	}
	if !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("Load() error = %v, want errors.Is ErrInvalidConfig", err)
	}
	if strings.Contains(err.Error(), "sk-secret") {
		t.Fatalf("Load() error leaked secret: %q", err.Error())
	}
	if !strings.Contains(err.Error(), "yaml") {
		t.Fatalf("Load() error = %q, want fixed yaml message", err.Error())
	}
}

func TestLoadRejectsUnknownYAMLFields(t *testing.T) {
	clearEnv(t)
	path := writeConfig(t, `
vault_root: /vault
data_dir: /data
api_keys:
  - key: "k"
    character: "alice"
unexpected_key: true
`)
	_, err := Load(path)
	if err == nil {
		t.Fatal("Load() error = nil, want error")
	}
	if !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("Load() error = %v, want errors.Is ErrInvalidConfig", err)
	}
	if !strings.Contains(err.Error(), "yaml") {
		t.Fatalf("Load() error = %q, want yaml message", err.Error())
	}
}

func TestLoadRejectsUnsafeCharacterNames(t *testing.T) {
	unsafe := []string{"../x", "a/b", ".", "Alice", "-alice", "a b"}
	tests := make([]struct {
		name    string
		yaml    string
		env     map[string]string
		wantErr string
	}, 0, len(unsafe)*2+2)
	for _, value := range unsafe {
		tests = append(tests, struct {
			name    string
			yaml    string
			env     map[string]string
			wantErr string
		}{
			name:    fmt.Sprintf("binding character %q", value),
			yaml:    fmt.Sprintf("vault_root: /vault\ndata_dir: /data\napi_keys:\n  - key: k\n    character: %q\n", value),
			wantErr: "api_keys[0].character",
		})
		tests = append(tests, struct {
			name    string
			yaml    string
			env     map[string]string
			wantErr string
		}{
			name:    fmt.Sprintf("cross read character %q", value),
			yaml:    fmt.Sprintf("vault_root: /vault\ndata_dir: /data\napi_keys:\n  - key: k\n    character: alice\n    cross_read:\n      - character: %q\n", value),
			wantErr: "cross_read[0].character",
		})
	}
	tests = append(tests,
		struct {
			name    string
			yaml    string
			env     map[string]string
			wantErr string
		}{
			name:    "binding character NUL",
			yaml:    "vault_root: /vault\ndata_dir: /data\n",
			env:     map[string]string{"YUI_MEMORY_API_KEYS_JSON": `[{"key":"k","character":"\u0000"}]`},
			wantErr: "api_keys[0].character",
		},
		struct {
			name    string
			yaml    string
			env     map[string]string
			wantErr string
		}{
			name:    "cross read character NUL",
			yaml:    "vault_root: /vault\ndata_dir: /data\n",
			env:     map[string]string{"YUI_MEMORY_API_KEYS_JSON": `[{"key":"k","character":"alice","cross_read":[{"character":"\u0000"}]}]`},
			wantErr: "cross_read[0].character",
		},
	)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearEnv(t)
			for k, v := range tt.env {
				t.Setenv(k, v)
			}
			path := writeConfig(t, tt.yaml)
			_, err := Load(path)
			if err == nil {
				t.Fatal("Load() error = nil, want error")
			}
			if !errors.Is(err, ErrInvalidConfig) {
				t.Fatalf("Load() error = %v, want errors.Is ErrInvalidConfig", err)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("Load() error = %q, want substring %q", err.Error(), tt.wantErr)
			}
		})
	}
}

func TestLoadAcceptsSafeCharacterNames(t *testing.T) {
	clearEnv(t)
	for _, name := range []string{"a", "alice", "alice_2-x", "0abc"} {
		path := writeConfig(t, fmt.Sprintf("vault_root: /vault\ndata_dir: /data\napi_keys:\n  - key: k\n    character: %q\n    cross_read:\n      - character: %q\n", name, name))
		got, err := Load(path)
		if err != nil {
			t.Errorf("Load() with character %q error = %v", name, err)
			continue
		}
		if got.APIKeys[0].Character != name {
			t.Errorf("binding character = %q, want %q", got.APIKeys[0].Character, name)
		}
	}
}

func TestConfigCharactersReturnsOwningCharactersOnly(t *testing.T) {
	cfg := Config{APIKeys: []model.APIKeyBinding{
		{Key: "k1", Character: "zeta", CrossRead: []model.CrossReadRule{{Character: "alice"}}},
		{Key: "k2", Character: "alice", CrossRead: []model.CrossReadRule{{Character: "bob"}}},
		{Key: "k3", Character: "alice"},
	}}
	got := cfg.Characters()
	want := []string{"alice", "zeta"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("Config.Characters() = %v, want %v", got, want)
	}
}

func TestLoadRecallConfigDefaultsAndOverrides(t *testing.T) {
	clearEnv(t)
	baseYAML := "vault_root: /vault\ndata_dir: /data\napi_keys:\n  - key: k\n    character: alice\n"

	defCfg, err := Load(writeConfig(t, baseYAML))
	if err != nil {
		t.Fatalf("Load(defaults) error = %v", err)
	}
	if got := defCfg.RemindWindowDuration(); got != 24*time.Hour {
		t.Errorf("default RemindWindowDuration = %v, want 24h", got)
	}
	if got := defCfg.OverdueGraceDuration(); got != 7*24*time.Hour {
		t.Errorf("default OverdueGraceDuration = %v, want 168h", got)
	}
	if got := defCfg.DefaultLocation().String(); got != "UTC" {
		t.Errorf("default DefaultLocation = %q, want UTC", got)
	}

	yamlCfg, err := Load(writeConfig(t, baseYAML+`
recall:
  remind_window: "48h"
  prospective_overdue_grace: "3d"
  default_timezone: "Europe/Berlin"
`))
	if err != nil {
		t.Fatalf("Load(yaml recall) error = %v", err)
	}
	if got := yamlCfg.RemindWindowDuration(); got != 48*time.Hour {
		t.Errorf("yaml RemindWindowDuration = %v, want 48h", got)
	}
	if got := yamlCfg.OverdueGraceDuration(); got != 72*time.Hour {
		t.Errorf("yaml OverdueGraceDuration = %v, want 72h", got)
	}
	if got := yamlCfg.DefaultLocation().String(); got != "Europe/Berlin" {
		t.Errorf("yaml DefaultLocation = %q, want Europe/Berlin", got)
	}

	// Explicit 0s must disable overdue grace instead of falling back to 7d.
	t.Setenv("YUI_MEMORY_PROSPECTIVE_OVERDUE_GRACE", "0s")
	t.Setenv("YUI_MEMORY_REMIND_WINDOW", "12h")
	t.Setenv("YUI_MEMORY_DEFAULT_TIMEZONE", "America/New_York")
	envCfg, err := Load(writeConfig(t, baseYAML))
	if err != nil {
		t.Fatalf("Load(env override) error = %v", err)
	}
	if got := envCfg.OverdueGraceDuration(); got != 0 {
		t.Errorf("env OverdueGraceDuration = %v, want 0s", got)
	}
	if got := envCfg.RemindWindowDuration(); got != 12*time.Hour {
		t.Errorf("env RemindWindowDuration = %v, want 12h", got)
	}
	if got := envCfg.DefaultLocation().String(); got != "America/New_York" {
		t.Errorf("env DefaultLocation = %q, want America/New_York", got)
	}

	for _, tc := range []struct {
		name string
		yaml string
	}{
		{"negative grace", baseYAML + "recall:\n  prospective_overdue_grace: \"-1h\"\n"},
		{"invalid grace", baseYAML + "recall:\n  prospective_overdue_grace: \"later\"\n"},
		{"zero remind window", baseYAML + "recall:\n  remind_window: \"0s\"\n"},
		{"invalid timezone", baseYAML + "recall:\n  default_timezone: \"Mars/Olympus\"\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clearEnv(t)
			_, err := Load(writeConfig(t, tc.yaml))
			if !errors.Is(err, ErrInvalidConfig) {
				t.Fatalf("Load(%s) error = %v, want ErrInvalidConfig", tc.name, err)
			}
		})
	}
}

func TestHelmConfigMapTemplateMatchesConfigLoad(t *testing.T) {
	clearEnv(t)
	raw, err := os.ReadFile(filepath.Join("..", "..", "charts", "yui-memory", "templates", "configmap.yaml"))
	if err != nil {
		t.Fatalf("read configmap.yaml: %v", err)
	}
	lines := strings.Split(string(raw), "\n")
	var block []string
	inBlock := false
	for _, line := range lines {
		if !inBlock {
			if strings.TrimSpace(line) == "config.yaml: |" {
				inBlock = true
			}
			continue
		}
		if len(line) > 0 && !strings.HasPrefix(line, "    ") {
			break
		}
		trimmed := strings.TrimPrefix(line, "    ")
		if strings.HasPrefix(strings.TrimSpace(trimmed), "{{-") {
			continue
		}
		replaced := strings.NewReplacer(
			`{{ .Values.config.addr | quote }}`, `":8090"`,
			`{{ .Values.config.vaultRoot | quote }}`, `"/vault"`,
			`{{ .Values.config.dataDir | quote }}`, `"/data"`,
			`{{ .Values.config.embedBaseUrl | quote }}`, `"http://embed.local"`,
			`{{ .Values.config.embedModel | quote }}`, `"embed-model"`,
			`{{ .Values.config.embedDim }}`, `1024`,
			`{{ .Values.config.rerankBaseUrl | quote }}`, `"http://rerank.local"`,
			`{{ .Values.config.rerankModel | quote }}`, `"rerank-model"`,
			`{{ .Values.config.remindWindow | quote }}`, `"24h"`,
			`{{ .Values.config.prospectiveOverdueGrace | quote }}`, `"168h"`,
			`{{ .Values.config.defaultTimezone | quote }}`, `"UTC"`,
		).Replace(trimmed)
		block = append(block, replaced)
	}
	if len(block) == 0 {
		t.Fatal("config.yaml block not found in charts/yui-memory/templates/configmap.yaml")
	}
	t.Setenv(EnvAPIKeysJSON, `[{"key":"k","character":"alice"}]`)
	cfgPath := writeConfig(t, strings.Join(block, "\n")+"\n")
	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Helm configmap config.yaml failed config.Load: %v\ncontent:\n%s", err, strings.Join(block, "\n"))
	}
	if cfg.Embed.BaseURL != "http://embed.local" || cfg.Rerank.BaseURL != "http://rerank.local" {
		t.Errorf("parsed embed=%+v rerank=%+v, want populated nested blocks", cfg.Embed, cfg.Rerank)
	}
	if cfg.RemindWindowDuration() != 24*time.Hour || cfg.OverdueGraceDuration() != 168*time.Hour || cfg.DefaultLocation().String() != "UTC" {
		t.Errorf("parsed recall=%+v, want 24h / 168h / UTC", cfg.Recall)
	}
}
