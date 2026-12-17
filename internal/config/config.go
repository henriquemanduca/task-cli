// Package config loads the user configuration file (YAML).
//
// Location: $TASK_CLI_CONFIG, or <os.UserConfigDir()>/task-cli/config.yaml
// (~/.config/task-cli/config.yaml on Linux). A missing file means defaults.
//
//	backend: vault # vault (default) | pocketbase
//	vault: ~/.task-cli-vault
//	pocketbase:
//	  url: https://pb.example.com
//	  token: $TASK_CLI_PB_TOKEN
//	  description_max: 50000
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// DefaultVault is used when no vault is configured.
const DefaultVault = "~/.task-cli-vault"

// DefaultDescriptionMax is the default maximum character length configured for
// task descriptions in PocketBase (overrides PocketBase's 5000 default).
const DefaultDescriptionMax = 50000

// Supported storage backends.
const (
	BackendVault      = "vault"
	BackendPocketBase = "pocketbase"
)

// PocketBaseConfig holds connection settings for the PocketBase backend.
type PocketBaseConfig struct {
	URL            string `yaml:"url"`
	Token          string `yaml:"token"`
	DescriptionMax int    `yaml:"description_max"`
}

// Config is the parsed configuration file.
type Config struct {
	Backend    string           `yaml:"backend"`
	Vault      string           `yaml:"vault"`
	PocketBase PocketBaseConfig `yaml:"pocketbase"`
}

// Path returns the configuration file location.
func Path() (string, error) {
	if p := os.Getenv("TASK_CLI_CONFIG"); p != "" {
		return p, nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("locating config directory: %w", err)
	}
	return filepath.Join(dir, "task-cli", "config.yaml"), nil
}

// Load reads the config file at path. A missing file yields the defaults.
// The vault path is expanded (~, $VARS) and made absolute; relative paths are
// resolved against the config file's folder.
// Environment overrides (TASK_CLI_BACKEND, TASK_CLI_PB_URL, TASK_CLI_PB_TOKEN,
// TASK_CLI_PB_DESCRIPTION_MAX) take precedence over file values.
func Load(path string) (*Config, error) {
	cfg := &Config{}
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	if err == nil {
		dec := yaml.NewDecoder(bytes.NewReader(data))
		dec.KnownFields(true)
		if err := dec.Decode(cfg); err != nil && !errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("parsing %s: %w", path, err)
		}
	}

	if envBackend := strings.TrimSpace(os.Getenv("TASK_CLI_BACKEND")); envBackend != "" {
		cfg.Backend = envBackend
	}
	cfg.Backend = strings.ToLower(strings.TrimSpace(cfg.Backend))
	if cfg.Backend == "" {
		cfg.Backend = BackendVault
	}
	if cfg.Backend != BackendVault && cfg.Backend != BackendPocketBase {
		return nil, fmt.Errorf("invalid backend %q (valid: %s, %s)", cfg.Backend, BackendVault, BackendPocketBase)
	}

	if strings.TrimSpace(cfg.Vault) == "" {
		cfg.Vault = DefaultVault
	}
	vault, err := ExpandPath(cfg.Vault, filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	cfg.Vault = vault

	cfg.PocketBase.URL = strings.TrimRight(strings.TrimSpace(os.ExpandEnv(cfg.PocketBase.URL)), "/")
	cfg.PocketBase.Token = strings.TrimSpace(os.ExpandEnv(cfg.PocketBase.Token))
	if envURL := strings.TrimSpace(os.Getenv("TASK_CLI_PB_URL")); envURL != "" {
		cfg.PocketBase.URL = strings.TrimRight(envURL, "/")
	}
	if envToken := strings.TrimSpace(os.Getenv("TASK_CLI_PB_TOKEN")); envToken != "" {
		cfg.PocketBase.Token = envToken
	}
	if envDescMax := strings.TrimSpace(os.Getenv("TASK_CLI_PB_DESCRIPTION_MAX")); envDescMax != "" {
		n, err := strconv.Atoi(envDescMax)
		if err != nil || n <= 0 {
			return nil, fmt.Errorf("invalid TASK_CLI_PB_DESCRIPTION_MAX %q (must be a positive integer)", envDescMax)
		}
		cfg.PocketBase.DescriptionMax = n
	}
	if cfg.PocketBase.DescriptionMax < 0 {
		return nil, fmt.Errorf("invalid pocketbase.description_max %d (must be a positive integer)", cfg.PocketBase.DescriptionMax)
	}
	if cfg.PocketBase.DescriptionMax == 0 {
		cfg.PocketBase.DescriptionMax = DefaultDescriptionMax
	}

	if cfg.Backend == BackendPocketBase {
		if err := validatePocketBase(cfg.PocketBase); err != nil {
			return nil, err
		}
	}

	return cfg, nil
}

func validatePocketBase(pb PocketBaseConfig) error {
	if pb.URL == "" {
		return errors.New("pocketbase.url is required when backend is 'pocketbase'")
	}
	u, err := url.Parse(pb.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("invalid pocketbase.url %q (must be http:// or https://)", pb.URL)
	}
	if pb.Token == "" {
		return errors.New("pocketbase.token is required when backend is 'pocketbase' (or set TASK_CLI_PB_TOKEN)")
	}
	return nil
}

// ExpandPath expands ~ and environment variables and makes p absolute
// (relative paths are joined to base).
func ExpandPath(p, base string) (string, error) {
	p = os.ExpandEnv(strings.TrimSpace(p))
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("expanding %q: %w", p, err)
		}
		p = filepath.Join(home, strings.TrimPrefix(p, "~"))
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(base, p)
	}
	return filepath.Clean(p), nil
}
