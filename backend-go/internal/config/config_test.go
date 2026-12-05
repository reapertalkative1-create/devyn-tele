package config_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"devyn/backend/internal/config"
)

func clearEnv(t *testing.T, keys ...string) {
	t.Helper()
	for _, k := range keys {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
}

func TestLoadRejectsMissingSecrets(t *testing.T) {
	clearEnv(t, "DEVYN_ADMIN_USER", "DEVYN_ADMIN_PASSWORD", "DEVYN_SESSION_SECRET")
	t.Setenv("DEVYN_ENV_FILE", filepath.Join(t.TempDir(), "missing.env"))
	if _, err := config.Load(); err == nil {
		t.Fatal("expected validation error for missing secrets")
	}
}

func TestLoadRejectsShortPassword(t *testing.T) {
	t.Setenv("DEVYN_ENV_FILE", filepath.Join(t.TempDir(), "missing.env"))
	t.Setenv("DEVYN_ADMIN_USER", "admin")
	t.Setenv("DEVYN_ADMIN_PASSWORD", "short")
	t.Setenv("DEVYN_SESSION_SECRET", "0123456789abcdef0123")
	if _, err := config.Load(); err == nil {
		t.Fatal("expected error for short password")
	}
}

func TestLoadReadsEnvironment(t *testing.T) {
	t.Setenv("DEVYN_ENV_FILE", filepath.Join(t.TempDir(), "missing.env"))
	t.Setenv("DEVYN_ENV", "test")
	t.Setenv("DEVYN_ADDR", "127.0.0.1:9999")
	t.Setenv("DEVYN_ADMIN_USER", "admin")
	t.Setenv("DEVYN_ADMIN_PASSWORD", "long-enough-password")
	t.Setenv("DEVYN_SESSION_SECRET", "0123456789abcdef0123")
	t.Setenv("DEVYN_WORKER_URL", "http://127.0.0.1:8090/")
	t.Setenv("DEVYN_WORKER_TIMEOUT", "5s")
	t.Setenv("DEVYN_DEFAULT_DELAY", "7")
	t.Setenv("DEVYN_MAX_PER_MINUTE", "15")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Addr != "127.0.0.1:9999" {
		t.Fatalf("addr = %q", cfg.Addr)
	}
	if cfg.WorkerURL != "http://127.0.0.1:8090" {
		t.Fatalf("worker url = %q (trailing slash must be trimmed)", cfg.WorkerURL)
	}
	if cfg.WorkerTimeout != 5*time.Second {
		t.Fatalf("timeout = %v", cfg.WorkerTimeout)
	}
	if cfg.DefaultDelaySeconds != 7 || cfg.MaxPerMinute != 15 {
		t.Fatalf("delay/rate = %d/%d", cfg.DefaultDelaySeconds, cfg.MaxPerMinute)
	}
}

func TestLoadDotEnvParsesFile(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	content := "# comment\nDEVYN_ADMIN_USER=fileuser\nDEVYN_ADMIN_PASSWORD=\"quoted-password\"\nexport DEVYN_SESSION_SECRET='0123456789abcdef0123'\n"
	if err := os.WriteFile(envPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DEVYN_ENV_FILE", envPath)
	clearEnv(t, "DEVYN_ADMIN_USER", "DEVYN_ADMIN_PASSWORD", "DEVYN_SESSION_SECRET")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.AdminUser != "fileuser" {
		t.Fatalf("admin user = %q", cfg.AdminUser)
	}
	if cfg.AdminPassword != "quoted-password" {
		t.Fatalf("password = %q", cfg.AdminPassword)
	}
	if cfg.SessionSecret != "0123456789abcdef0123" {
		t.Fatalf("secret = %q", cfg.SessionSecret)
	}
}

func TestEnvironmentWinsOverDotEnv(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	if err := os.WriteFile(envPath, []byte("DEVYN_ADMIN_USER=fileuser\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DEVYN_ENV_FILE", envPath)
	t.Setenv("DEVYN_ADMIN_USER", "envuser")
	t.Setenv("DEVYN_ADMIN_PASSWORD", "long-enough-password")
	t.Setenv("DEVYN_SESSION_SECRET", "0123456789abcdef0123")

	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AdminUser != "envuser" {
		t.Fatalf("env should win, got %q", cfg.AdminUser)
	}
}
