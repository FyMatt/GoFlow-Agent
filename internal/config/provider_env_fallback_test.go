package config

import (
	"os"
	"path/filepath"
	"testing"
)

func writeProviderConfig(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "goflow.yaml")
	body = body + `default_agent: chat
agents:
  chat:
    provider: primary
    max_iterations: 8
`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestProviderAPIKeyFallsBackToEnv(t *testing.T) {
	t.Setenv("GOFLOW_DATA_ROOT", t.TempDir())
	t.Setenv("GOFLOW_API_KEY", "env-secret")
	path := writeProviderConfig(t, `providers:
  primary:
    provider: openai-compatible
    base_url: https://api.deepseek.com/v1
    api_key: secret://providers/primary/api_key
    model: deepseek-flash
`)
	cfg, err := LoadForWorkspace(path, t.TempDir())
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if cfg.Providers["primary"].APIKey != "env-secret" {
		t.Fatalf("expected env fallback api key, got %q", cfg.Providers["primary"].APIKey)
	}
}

func TestProviderSpecificEnvWinsOverSharedKey(t *testing.T) {
	t.Setenv("GOFLOW_DATA_ROOT", t.TempDir())
	t.Setenv("GOFLOW_API_KEY", "shared-secret")
	t.Setenv("GOFLOW_PROVIDER_PRIMARY_API_KEY", "specific-secret")
	path := writeProviderConfig(t, `providers:
  primary:
    provider: openai-compatible
    base_url: https://api.deepseek.com/v1
    api_key: secret://providers/primary/api_key
    model: deepseek-flash
`)
	cfg, err := LoadForWorkspace(path, t.TempDir())
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if cfg.Providers["primary"].APIKey != "specific-secret" {
		t.Fatalf("expected provider-specific env to win, got %q", cfg.Providers["primary"].APIKey)
	}
}

func TestProviderMissingSecretWithoutEnvStaysUnconfigured(t *testing.T) {
	t.Setenv("GOFLOW_DATA_ROOT", t.TempDir())
	t.Setenv("GOFLOW_API_KEY", "")
	path := writeProviderConfig(t, `providers:
  primary:
    provider: openai-compatible
    base_url: https://api.deepseek.com/v1
    api_key: secret://providers/primary/api_key
    model: deepseek-flash
`)
	cfg, err := LoadForWorkspace(path, t.TempDir())
	if err != nil {
		t.Fatalf("missing secret must not fail loading: %v", err)
	}
	if cfg.Providers["primary"].APIKey != "" {
		t.Fatalf("expected unconfigured provider, got %q", cfg.Providers["primary"].APIKey)
	}
}

func TestProviderBaseURLAndModelEnvFallback(t *testing.T) {
	t.Setenv("GOFLOW_DATA_ROOT", t.TempDir())
	t.Setenv("GOFLOW_API_KEY", "env-secret")
	t.Setenv("GOFLOW_BASE_URL", "https://api.example.com/v1")
	t.Setenv("GOFLOW_MODEL", "fallback-model")
	path := writeProviderConfig(t, `providers:
  primary:
    provider: openai-compatible
    api_key: secret://providers/primary/api_key
`)
	cfg, err := LoadForWorkspace(path, t.TempDir())
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	provider := cfg.Providers["primary"]
	if provider.BaseURL != "https://api.example.com/v1" || provider.Model != "fallback-model" {
		t.Fatalf("expected env endpoint fallback, got base_url=%q model=%q", provider.BaseURL, provider.Model)
	}
}
