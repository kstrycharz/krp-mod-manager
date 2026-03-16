package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

// DefaultSupabaseURL and DefaultSupabaseAnonKey are set at compile time via
// -ldflags so the distributed .exe has credentials baked in without requiring
// users to configure anything.
//
// Build example (set env vars first):
//
//	go build -ldflags "-X krp-content-manager/internal/config.DefaultSupabaseURL=https://xxxx.supabase.co \
//	                   -X krp-content-manager/internal/config.DefaultSupabaseAnonKey=eyJhbGc..." .
//
// The anon key is intentionally public — Supabase Row Level Security is the
// actual security boundary. The service role key must never be used here.
var (
	DefaultSupabaseURL     = "" // set via -ldflags at build time
	DefaultSupabaseAnonKey = "" // set via -ldflags at build time
)

type Config struct {
	KRPModsPath    string `json:"krp_mods_path"`
	SupabaseURL    string `json:"supabase_url,omitempty"`
	SupabaseAnonKey string `json:"supabase_anon_key,omitempty"`
}

func DefaultKRPModsPath() string {
	if runtime.GOOS == "windows" {
		docs := filepath.Join(os.Getenv("USERPROFILE"), "Documents")
		return filepath.Join(docs, "PiBoSo", "Kart Racing Pro", "mods")
	}
	// Linux/Mac fallback
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Documents", "PiBoSo", "Kart Racing Pro", "mods")
}

func configPath() string {
	exe, _ := os.Executable()
	return filepath.Join(filepath.Dir(exe), "krp-cm-config.json")
}

func Load() (*Config, error) {
	cfg := &Config{
		KRPModsPath:     DefaultKRPModsPath(),
		SupabaseURL:     DefaultSupabaseURL,
		SupabaseAnonKey: DefaultSupabaseAnonKey,
	}

	data, err := os.ReadFile(configPath())
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return nil, fmt.Errorf("reading config: %w", err)
	}

	// Unmarshal into a temp struct so we can merge without overwriting compiled
	// defaults with empty strings from the JSON file.
	var fromFile Config
	if err := json.Unmarshal(data, &fromFile); err != nil {
		return nil, fmt.Errorf("parsing config: %w", err)
	}

	if fromFile.KRPModsPath != "" {
		cfg.KRPModsPath = fromFile.KRPModsPath
	}
	// JSON config values take precedence over compiled defaults only when
	// explicitly set (non-empty).
	if fromFile.SupabaseURL != "" {
		cfg.SupabaseURL = fromFile.SupabaseURL
	}
	if fromFile.SupabaseAnonKey != "" {
		cfg.SupabaseAnonKey = fromFile.SupabaseAnonKey
	}

	return cfg, nil
}

func (c *Config) Save() error {
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return fmt.Errorf("marshaling config: %w", err)
	}
	return os.WriteFile(configPath(), data, 0644)
}
