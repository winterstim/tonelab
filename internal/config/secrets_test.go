package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/winterstim/tonelab/internal/config"
	"github.com/winterstim/tonelab/internal/secrets"
)

func TestKeysMoveFromFileToStore(t *testing.T) {
	old := secrets.Default
	secrets.Default = secrets.NewMemory()
	defer func() { secrets.Default = old }()
	t.Setenv(config.LLMKeyEnv, "")

	path := filepath.Join(t.TempDir(), "config.json")
	body := `{"llm":{"base_url":"http://localhost:11434/v1","api_key":"sk-old","model":"m"},"daw":{"backend":"flstudio"}}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.LLM.APIKey != "sk-old" {
		t.Fatalf("key not loaded: %q", got.LLM.APIKey)
	}
	onDisk, fixtureErr := os.ReadFile(path) // #nosec G304 -- The path is created by the test or points to a repository fixture.
	if fixtureErr != nil {
		t.Fatal(fixtureErr)
	}
	if strings.Contains(string(onDisk), "sk-old") {
		t.Fatalf("key still in file: %s", onDisk)
	}
	if v, fixtureErr := secrets.Default.Get("llm-api-key"); fixtureErr != nil {
		t.Fatal(fixtureErr)
	} else if v != "sk-old" {
		t.Fatalf("key not in store: %q", v)
	}
	// Loads again from the store alone.
	again, err := config.Load(path)
	if err != nil || again.LLM.APIKey != "sk-old" {
		t.Fatalf("reload: %q %v", again.LLM.APIKey, err)
	}
}

func TestEnvironmentOverridesStore(t *testing.T) {
	old := secrets.Default
	secrets.Default = secrets.NewMemory()
	defer func() { secrets.Default = old }()
	if err := secrets.Default.Set("llm-api-key", "from-store"); err != nil {
		t.Fatal(err)
	}
	t.Setenv(config.LLMKeyEnv, "from-env")

	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"llm":{"base_url":"http://x/v1","model":"m"},"daw":{"backend":"flstudio"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := config.Load(path)
	if err != nil || got.LLM.APIKey != "from-env" {
		t.Fatalf("got %q %v", got.LLM.APIKey, err)
	}
}
