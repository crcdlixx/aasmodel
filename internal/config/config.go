package config

import (
	"encoding/json"
	"fmt"
	"os"
	"time"
)

type Config struct {
	Listen               string                  `json:"listen"`
	LogLevel             Level                   `json:"log_level"`
	KeysFile             string                  `json:"keys_file"`
	RequireKey           bool                    `json:"require_key"`
	KeysReloadInterval   Duration                `json:"keys_reload_interval"`
	KeysAutosaveInterval Duration                `json:"keys_autosave_interval"`
	RewriteModel         RewriteModelConfig      `json:"rewrite_model"`
	DefaultUpstream      string                  `json:"default_upstream"`
	AllowPassthrough     bool                    `json:"allow_passthrough_models"`
	DefaultPricePer1K    int64                   `json:"default_price_per_1k_tokens"`
	Upstreams            map[string]Upstream     `json:"upstreams"`
	Groups               map[string][]AliasEntry `json:"groups,omitempty"`
	Aliases              Aliases                 `json:"aliases"`
}

type RewriteModelConfig struct {
	Response bool `json:"response"`
	Stream   bool `json:"stream"`
}

type Upstream struct {
	BaseURL     string            `json:"base_url"`
	APIKey      string            `json:"api_key,omitempty"`
	APIKeyEnv   string            `json:"api_key_env,omitempty"`
	AuthHeader  string            `json:"auth_header,omitempty"` // default: Authorization
	AuthPrefix  string            `json:"auth_prefix,omitempty"` // default: Bearer
	Headers     map[string]string `json:"headers,omitempty"`
	DefaultQS   map[string]string `json:"default_query,omitempty"`
	TimeoutSecs int               `json:"timeout_secs,omitempty"` // default: 120
}

type AliasEntry struct {
	Upstream string `json:"upstream"`
	Model    string `json:"model"`
	Weight   int    `json:"weight"`
}

func Default(keysFile string) Config {
	return Config{
		Listen:               "127.0.0.1:8080",
		LogLevel:             LevelInfo,
		KeysFile:             keysFile,
		RequireKey:           true,
		KeysReloadInterval:   Duration(5 * time.Second),
		KeysAutosaveInterval: Duration(2 * time.Second),
		RewriteModel: RewriteModelConfig{
			Response: true,
			Stream:   false,
		},
		DefaultUpstream:   "openai",
		AllowPassthrough:  false,
		DefaultPricePer1K: 0,
		Upstreams: map[string]Upstream{
			"openai": {
				BaseURL:   "https://api.openai.com",
				APIKeyEnv: "OPENAI_API_KEY",
			},
		},
		Groups: map[string][]AliasEntry{
			"default": {
				{Upstream: "openai", Model: "gpt-4o-mini", Weight: 1},
			},
		},
		Aliases: Aliases{
			"alias-default": {Group: "default", PricePer1KTokens: 0},
		},
	}
}

func Load(path string) (Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	if !json.Valid(b) {
		return Config{}, fmt.Errorf("invalid json")
	}

	var cfg Config
	if err := json.Unmarshal(b, &cfg); err != nil {
		return Config{}, err
	}
	if cfg.Listen == "" {
		cfg.Listen = "127.0.0.1:8080"
	}
	if cfg.KeysFile == "" {
		cfg.KeysFile = "keys.json"
	}
	if cfg.KeysReloadInterval == 0 {
		cfg.KeysReloadInterval = Duration(5 * time.Second)
	}
	if cfg.KeysAutosaveInterval == 0 {
		cfg.KeysAutosaveInterval = Duration(2 * time.Second)
	}
	if cfg.DefaultUpstream == "" {
		cfg.DefaultUpstream = "openai"
	}
	if cfg.Upstreams == nil {
		cfg.Upstreams = map[string]Upstream{}
	}
	if cfg.Groups == nil {
		cfg.Groups = map[string][]AliasEntry{}
	}
	if cfg.Aliases == nil {
		cfg.Aliases = Aliases{}
	}
	return cfg, nil
}

func Save(path string, cfg Config) error {
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	return os.WriteFile(path, b, 0o644)
}
