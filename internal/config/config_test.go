package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoad(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("TASK_CLI_BACKEND", "")
	t.Setenv("TASK_CLI_PB_URL", "")
	t.Setenv("TASK_CLI_PB_TOKEN", "")
	t.Setenv("TASK_CLI_PB_DESCRIPTION_MAX", "")
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")

	// Missing file → default vault in $HOME.
	cfg, err := Load(path)
	if err != nil || cfg.Vault != filepath.Join(home, ".task-cli-vault") || cfg.Backend != BackendVault {
		t.Fatalf("default: got %+v, %v", cfg, err)
	}

	cases := map[string]string{
		"vault: ~/notes/tasks\n":   filepath.Join(home, "notes", "tasks"),
		"vault: /abs/vault\n":      "/abs/vault",
		"vault: rel\n":             filepath.Join(dir, "rel"),
		"vault: $HOME/env-vault\n": filepath.Join(home, "env-vault"),
		"# only a comment\n":       filepath.Join(home, ".task-cli-vault"),
		"":                         filepath.Join(home, ".task-cli-vault"),
	}
	for content, want := range cases {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load(path)
		if err != nil || cfg.Vault != want || cfg.Backend != BackendVault {
			t.Errorf("%q: got %+v, %v; want %s", content, cfg, err, want)
		}
	}

	if err := os.WriteFile(path, []byte("valt: typo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "valt") {
		t.Errorf("expected unknown key error, got %v", err)
	}
}

func TestLoadPocketBase(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("TASK_CLI_BACKEND", "")
	t.Setenv("TASK_CLI_PB_URL", "")
	t.Setenv("TASK_CLI_PB_TOKEN", "")
	t.Setenv("TASK_CLI_PB_DESCRIPTION_MAX", "")
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")

	t.Run("valid pocketbase config", func(t *testing.T) {
		content := "backend: pocketbase\npocketbase:\n  url: https://pb.example.com/\n  token: secret-token\n"
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load(path)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.Backend != BackendPocketBase {
			t.Errorf("backend = %q, want %q", cfg.Backend, BackendPocketBase)
		}
		if cfg.PocketBase.URL != "https://pb.example.com" {
			t.Errorf("url = %q, want trimmed URL", cfg.PocketBase.URL)
		}
		if cfg.PocketBase.Token != "secret-token" {
			t.Errorf("token = %q, want secret-token", cfg.PocketBase.Token)
		}
		if cfg.PocketBase.DescriptionMax != DefaultDescriptionMax {
			t.Errorf("description_max = %d, want default %d", cfg.PocketBase.DescriptionMax, DefaultDescriptionMax)
		}
	})

	t.Run("custom description_max", func(t *testing.T) {
		content := "backend: pocketbase\npocketbase:\n  url: https://pb.example.com\n  token: secret\n  description_max: 100000\n"
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load(path)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.PocketBase.DescriptionMax != 100000 {
			t.Errorf("description_max = %d, want 100000", cfg.PocketBase.DescriptionMax)
		}
	})

	t.Run("negative description_max", func(t *testing.T) {
		content := "backend: pocketbase\npocketbase:\n  url: https://pb.example.com\n  token: secret\n  description_max: -10\n"
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "pocketbase.description_max") {
			t.Errorf("expected invalid description_max error, got %v", err)
		}
	})

	t.Run("missing url", func(t *testing.T) {
		content := "backend: pocketbase\npocketbase:\n  token: secret\n"
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "pocketbase.url") {
			t.Errorf("expected missing url error, got %v", err)
		}
	})

	t.Run("invalid url scheme", func(t *testing.T) {
		content := "backend: pocketbase\npocketbase:\n  url: ftp://pb.example.com\n  token: secret\n"
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "invalid pocketbase.url") {
			t.Errorf("expected invalid url error, got %v", err)
		}
	})

	t.Run("missing token", func(t *testing.T) {
		content := "backend: pocketbase\npocketbase:\n  url: https://pb.example.com\n"
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "pocketbase.token") {
			t.Errorf("expected missing token error, got %v", err)
		}
	})

	t.Run("env overrides", func(t *testing.T) {
		if err := os.WriteFile(path, []byte("backend: vault\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Setenv("TASK_CLI_BACKEND", "pocketbase")
		t.Setenv("TASK_CLI_PB_URL", "http://127.0.0.1:8090/")
		t.Setenv("TASK_CLI_PB_TOKEN", "env-token")
		t.Setenv("TASK_CLI_PB_DESCRIPTION_MAX", "75000")
		cfg, err := Load(path)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.Backend != BackendPocketBase || cfg.PocketBase.URL != "http://127.0.0.1:8090" || cfg.PocketBase.Token != "env-token" || cfg.PocketBase.DescriptionMax != 75000 {
			t.Errorf("unexpected cfg: %+v", cfg)
		}
	})

	t.Run("invalid env description_max", func(t *testing.T) {
		if err := os.WriteFile(path, []byte("backend: vault\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, bad := range []string{"0", "-5", "abc"} {
			t.Setenv("TASK_CLI_PB_DESCRIPTION_MAX", bad)
			if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "TASK_CLI_PB_DESCRIPTION_MAX") {
				t.Errorf("expected error for TASK_CLI_PB_DESCRIPTION_MAX=%q, got %v", bad, err)
			}
		}
	})

	t.Run("invalid backend", func(t *testing.T) {
		if err := os.WriteFile(path, []byte("backend: sqlite\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "invalid backend") {
			t.Errorf("expected invalid backend error, got %v", err)
		}
	})
}

func TestPath(t *testing.T) {
	t.Setenv("TASK_CLI_CONFIG", "/custom/config.yaml")
	if p, _ := Path(); p != "/custom/config.yaml" {
		t.Errorf("env override: %s", p)
	}
	t.Setenv("TASK_CLI_CONFIG", "")
	t.Setenv("XDG_CONFIG_HOME", "/xdg")
	if p, _ := Path(); p != "/xdg/task-cli/config.yaml" {
		t.Errorf("xdg: %s", p)
	}
}
