package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/yw0nam/yui-memory/internal/model"
)

var ErrInvalidConfig = errors.New("invalid config")

const (
	EnvAddr                    = "YUI_MEMORY_ADDR"
	EnvVaultRoot               = "YUI_MEMORY_VAULT_ROOT"
	EnvDataDir                 = "YUI_MEMORY_DATA_DIR"
	EnvConfig                  = "YUI_MEMORY_CONFIG"
	EnvAPIKeysJSON             = "YUI_MEMORY_API_KEYS_JSON"
	EnvEmbedBaseURL            = "YUI_MEMORY_EMBED_BASE_URL"
	EnvEmbedAPIKey             = "YUI_MEMORY_EMBED_API_KEY"
	EnvEmbedModel              = "YUI_MEMORY_EMBED_MODEL"
	EnvEmbedDim                = "YUI_MEMORY_EMBED_DIM"
	EnvRerankBaseURL           = "YUI_MEMORY_RERANK_BASE_URL"
	EnvRerankAPIKey            = "YUI_MEMORY_RERANK_API_KEY"
	EnvRerankModel             = "YUI_MEMORY_RERANK_MODEL"
	EnvRemindWindow            = "YUI_MEMORY_REMIND_WINDOW"
	EnvProspectiveOverdueGrace = "YUI_MEMORY_PROSPECTIVE_OVERDUE_GRACE"
	EnvDefaultTimezone         = "YUI_MEMORY_DEFAULT_TIMEZONE"

	defaultAddr         = ":8090"
	defaultRemindWindow = 24 * time.Hour
	defaultOverdueGrace = 7 * 24 * time.Hour
)

var characterSegmentRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

type Config struct {
	Addr      string                `yaml:"addr"`
	VaultRoot string                `yaml:"vault_root"`
	DataDir   string                `yaml:"data_dir"`
	APIKeys   []model.APIKeyBinding `yaml:"api_keys"`
	Embed     EmbedConfig           `yaml:"embed"`
	Rerank    RerankConfig          `yaml:"rerank"`
	Recall    RecallConfig          `yaml:"recall"`
}

type RecallConfig struct {
	RemindWindow            string `yaml:"remind_window"`
	ProspectiveOverdueGrace string `yaml:"prospective_overdue_grace"`
	DefaultTimezone         string `yaml:"default_timezone"`
}

type EmbedConfig struct {
	BaseURL string `yaml:"base_url"`
	APIKey  string `yaml:"api_key"`
	Model   string `yaml:"model"`
	Dim     int    `yaml:"dim"`
}

type RerankConfig struct {
	BaseURL string `yaml:"base_url"`
	APIKey  string `yaml:"api_key"`
	Model   string `yaml:"model"`
}

func Load(path string) (*Config, error) {
	if path == "" {
		path = os.Getenv(EnvConfig)
	}
	cfg := &Config{Addr: defaultAddr}
	if path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("config.Load: read %s: %w", path, err)
		}
		dec := yaml.NewDecoder(bytes.NewReader(data))
		dec.KnownFields(true)
		if err := dec.Decode(cfg); err != nil && !errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("%w: parse yaml", ErrInvalidConfig)
		}
	}
	if err := applyEnv(cfg); err != nil {
		return nil, err
	}
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func applyEnv(cfg *Config) error {
	overrideString(&cfg.Addr, EnvAddr)
	overrideString(&cfg.VaultRoot, EnvVaultRoot)
	overrideString(&cfg.DataDir, EnvDataDir)
	overrideString(&cfg.Embed.BaseURL, EnvEmbedBaseURL)
	overrideString(&cfg.Embed.APIKey, EnvEmbedAPIKey)
	overrideString(&cfg.Embed.Model, EnvEmbedModel)
	overrideString(&cfg.Rerank.BaseURL, EnvRerankBaseURL)
	overrideString(&cfg.Rerank.APIKey, EnvRerankAPIKey)
	overrideString(&cfg.Rerank.Model, EnvRerankModel)
	overrideString(&cfg.Recall.RemindWindow, EnvRemindWindow)
	overrideString(&cfg.Recall.ProspectiveOverdueGrace, EnvProspectiveOverdueGrace)
	overrideString(&cfg.Recall.DefaultTimezone, EnvDefaultTimezone)

	if raw := os.Getenv(EnvAPIKeysJSON); raw != "" {
		var bindings []model.APIKeyBinding
		if err := json.Unmarshal([]byte(raw), &bindings); err != nil {
			return fmt.Errorf("%w: %s: invalid JSON", ErrInvalidConfig, EnvAPIKeysJSON)
		}
		cfg.APIKeys = bindings
	}
	if raw := os.Getenv(EnvEmbedDim); raw != "" {
		dim, err := strconv.Atoi(raw)
		if err != nil {
			return fmt.Errorf("%w: %s: invalid integer", ErrInvalidConfig, EnvEmbedDim)
		}
		cfg.Embed.Dim = dim
	}
	return nil
}

func overrideString(dst *string, env string) {
	if v := os.Getenv(env); v != "" {
		*dst = v
	}
}

func (c Config) Characters() []string {
	seen := make(map[string]struct{}, len(c.APIKeys))
	characters := make([]string, 0, len(c.APIKeys))
	for _, binding := range c.APIKeys {
		if binding.Character == "" {
			continue
		}
		if _, ok := seen[binding.Character]; ok {
			continue
		}
		seen[binding.Character] = struct{}{}
		characters = append(characters, binding.Character)
	}
	sort.Strings(characters)
	return characters
}

func (c *Config) validate() error {
	if strings.TrimSpace(c.Addr) == "" {
		return fmt.Errorf("%w: addr is required", ErrInvalidConfig)
	}
	if strings.TrimSpace(c.VaultRoot) == "" {
		return fmt.Errorf("%w: vault_root is required", ErrInvalidConfig)
	}
	if strings.TrimSpace(c.DataDir) == "" {
		return fmt.Errorf("%w: data_dir is required", ErrInvalidConfig)
	}
	if len(c.APIKeys) == 0 {
		return fmt.Errorf("%w: api_keys is required", ErrInvalidConfig)
	}
	seen := make(map[string]struct{}, len(c.APIKeys))
	for i, binding := range c.APIKeys {
		if binding.Key == "" {
			return fmt.Errorf("%w: api_keys[%d].key is required", ErrInvalidConfig, i)
		}
		if _, dup := seen[binding.Key]; dup {
			return fmt.Errorf("%w: duplicate api key binding at api_keys[%d]", ErrInvalidConfig, i)
		}
		seen[binding.Key] = struct{}{}
		if !characterSegmentRe.MatchString(binding.Character) {
			return fmt.Errorf("%w: api_keys[%d].character must be a safe path segment", ErrInvalidConfig, i)
		}
		for j, rule := range binding.CrossRead {
			if !characterSegmentRe.MatchString(rule.Character) {
				return fmt.Errorf("%w: api_keys[%d].cross_read[%d].character must be a safe path segment", ErrInvalidConfig, i, j)
			}
		}
	}
	if c.Embed.Dim < 0 {
		return fmt.Errorf("%w: embed.dim must be >= 0", ErrInvalidConfig)
	}
	return c.validateRecall()
}

func (c *Config) validateRecall() error {
	if raw := strings.TrimSpace(c.Recall.RemindWindow); raw != "" {
		d, err := parseDuration(raw)
		if err != nil || d <= 0 {
			return fmt.Errorf("%w: recall.remind_window must be a positive duration", ErrInvalidConfig)
		}
	}
	if raw := strings.TrimSpace(c.Recall.ProspectiveOverdueGrace); raw != "" {
		d, err := parseDuration(raw)
		if err != nil || d < 0 {
			return fmt.Errorf("%w: recall.prospective_overdue_grace must be a non-negative duration", ErrInvalidConfig)
		}
	}
	if tz := strings.TrimSpace(c.Recall.DefaultTimezone); tz != "" {
		if _, err := time.LoadLocation(tz); err != nil {
			return fmt.Errorf("%w: recall.default_timezone must be a valid IANA timezone", ErrInvalidConfig)
		}
	}
	return nil
}

func parseDuration(raw string) (time.Duration, error) {
	s := strings.TrimSpace(raw)
	if strings.HasSuffix(s, "d") {
		days, err := strconv.Atoi(strings.TrimSuffix(s, "d"))
		if err != nil || days < 0 || days > 36500 {
			return 0, fmt.Errorf("invalid day duration %q", raw)
		}
		return time.Duration(days) * 24 * time.Hour, nil
	}
	return time.ParseDuration(s)
}

func (c Config) RemindWindowDuration() time.Duration {
	if raw := strings.TrimSpace(c.Recall.RemindWindow); raw != "" {
		if d, err := parseDuration(raw); err == nil && d > 0 {
			return d
		}
	}
	return defaultRemindWindow
}

func (c Config) OverdueGraceDuration() time.Duration {
	if raw := strings.TrimSpace(c.Recall.ProspectiveOverdueGrace); raw != "" {
		if d, err := parseDuration(raw); err == nil && d >= 0 {
			return d
		}
	}
	return defaultOverdueGrace
}

func (c Config) DefaultLocation() *time.Location {
	if tz := strings.TrimSpace(c.Recall.DefaultTimezone); tz != "" {
		if loc, err := time.LoadLocation(tz); err == nil {
			return loc
		}
	}
	return time.UTC
}
