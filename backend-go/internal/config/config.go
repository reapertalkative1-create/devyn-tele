package config

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Config holds runtime settings loaded from the environment (and an optional
// .env file). No secret is ever hardcoded here.
type Config struct {
	Env         string
	Addr        string
	DataDir     string
	FrontendDir string

	WorkerURL     string
	WorkerToken   string
	WorkerTimeout time.Duration

	AdminUser     string
	AdminPassword string
	SessionSecret string
	SessionTTL    time.Duration

	DefaultDelaySeconds int
	MaxPerMinute        int
}

// Load reads .env (searching a few parent levels) and builds a validated Config.
func Load() (*Config, error) {
	if err := LoadDotEnv(); err != nil {
		return nil, err
	}

	cfg := &Config{
		Env:                 env("DEVYN_ENV", "development"),
		Addr:                env("DEVYN_ADDR", "127.0.0.1:8080"),
		DataDir:             env("DEVYN_DATA_DIR", "data"),
		FrontendDir:         env("DEVYN_FRONTEND_DIR", "frontend"),
		WorkerURL:           strings.TrimRight(env("DEVYN_WORKER_URL", "http://127.0.0.1:8090"), "/"),
		WorkerToken:         env("DEVYN_WORKER_TOKEN", ""),
		WorkerTimeout:       envDuration("DEVYN_WORKER_TIMEOUT", 30*time.Second),
		AdminUser:           env("DEVYN_ADMIN_USER", ""),
		AdminPassword:       env("DEVYN_ADMIN_PASSWORD", ""),
		SessionSecret:       env("DEVYN_SESSION_SECRET", ""),
		SessionTTL:          envDuration("DEVYN_SESSION_TTL", 12*time.Hour),
		DefaultDelaySeconds: envInt("DEVYN_DEFAULT_DELAY", 4),
		MaxPerMinute:        envInt("DEVYN_MAX_PER_MINUTE", 20),
	}

	var problems []string
	if cfg.AdminUser == "" {
		problems = append(problems, "DEVYN_ADMIN_USER is empty")
	}
	if len(cfg.AdminPassword) < 8 {
		problems = append(problems, "DEVYN_ADMIN_PASSWORD must be at least 8 characters")
	}
	if len(cfg.SessionSecret) < 16 {
		problems = append(problems, "DEVYN_SESSION_SECRET must be at least 16 characters")
	}
	if cfg.DefaultDelaySeconds < 0 {
		problems = append(problems, "DEVYN_DEFAULT_DELAY must be >= 0")
	}
	if cfg.MaxPerMinute < 1 {
		problems = append(problems, "DEVYN_MAX_PER_MINUTE must be >= 1")
	}
	if len(problems) > 0 {
		return nil, fmt.Errorf("invalid configuration: %s (run install.bat to generate .env)", strings.Join(problems, "; "))
	}

	if abs, err := filepath.Abs(cfg.DataDir); err == nil {
		cfg.DataDir = abs
	}
	if abs, err := filepath.Abs(cfg.FrontendDir); err == nil {
		cfg.FrontendDir = abs
	}
	return cfg, nil
}

// LoadDotEnv walks up from the working directory looking for a .env file and
// sets any variable that is not already present in the process environment.
func LoadDotEnv() error {
	path, ok := findEnvFile()
	if !ok {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		key, value, found := strings.Cut(line, "=")
		if !found {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if len(value) >= 2 {
			if (value[0] == '"' && value[len(value)-1] == '"') || (value[0] == '\'' && value[len(value)-1] == '\'') {
				value = value[1 : len(value)-1]
			}
		}
		if _, exists := os.LookupEnv(key); !exists {
			if err := os.Setenv(key, value); err != nil {
				return err
			}
		}
	}
	return scanner.Err()
}

func findEnvFile() (string, bool) {
	if explicit := os.Getenv("DEVYN_ENV_FILE"); explicit != "" {
		if info, err := os.Stat(explicit); err == nil && !info.IsDir() {
			return explicit, true
		}
		// An explicit path that does not exist disables discovery, so callers
		// (and tests) can run without picking up an unrelated parent .env.
		return "", false
	}
	dir, err := os.Getwd()
	if err != nil {
		return "", false
	}
	for i := 0; i < 4; i++ {
		candidate := filepath.Join(dir, ".env")
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", false
}

func env(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return def
}

func envInt(key string, def int) int {
	if v, ok := os.LookupEnv(key); ok {
		if parsed, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return parsed
		}
	}
	return def
}

func envDuration(key string, def time.Duration) time.Duration {
	if v, ok := os.LookupEnv(key); ok {
		if parsed, err := time.ParseDuration(strings.TrimSpace(v)); err == nil {
			return parsed
		}
		if secs, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return time.Duration(secs) * time.Second
		}
	}
	return def
}
