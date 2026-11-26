package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/winterstim/tonelab/internal/agent"
	"github.com/winterstim/tonelab/internal/config"
	"github.com/winterstim/tonelab/internal/search"
)

func settingsService(t *testing.T) (*SettingsService, string) {
	t.Helper()

	path := filepath.Join(t.TempDir(), "config.json")
	settings := config.Config{
		LLM: config.LLM{BaseURL: "http://localhost:11434/v1", APIKey: "secret-key", Model: "m"},
		DAW: config.DAW{Backend: "flstudio"},
	}
	if err := config.Save(path, settings); err != nil {
		t.Fatalf("could not write the test config: %v", err)
	}

	live := agent.NewOrchestrator(agent.Config{}, nil)
	previews := agent.NewOrchestrator(agent.Config{}, nil)
	return NewSettingsService(path, live, previews, nil), path
}

// A key that never leaves the backend cannot be read off a screen, copied out
// of a screenshot, or logged by accident.
func TestTheKeyIsNeverSentToTheScreen(t *testing.T) {
	service, _ := settingsService(t)

	settings, err := service.Get()
	if err != nil {
		t.Fatalf("unexpected Go error: %v", err)
	}

	encoded, fixtureErr := json.Marshal(settings)
	if fixtureErr != nil {
		t.Fatal(fixtureErr)
	}
	if strings.Contains(string(encoded), "secret-key") {
		t.Fatalf("the key reached the screen: %s", encoded)
	}
	if !settings.APIKeySet {
		t.Error("the screen still has to know a key is set")
	}
}

// A user editing the model name must not have to retype a secret they cannot
// see.
func TestSavingWithoutAKeyKeepsTheOne(t *testing.T) {
	service, path := settingsService(t)

	current, fixtureErr := service.Get()
	if fixtureErr != nil {
		t.Fatal(fixtureErr)
	}
	current.Model = "another-model"
	if _, err := service.Save(current, "", ""); err != nil {
		t.Fatalf("unexpected Go error: %v", err)
	}

	saved, err := config.Load(path)
	if err != nil {
		t.Fatalf("the saved file does not load: %v", err)
	}
	if saved.LLM.APIKey != "secret-key" {
		t.Fatalf("the key was lost: %q", saved.LLM.APIKey)
	}
	if saved.LLM.Model != "another-model" {
		t.Fatalf("the change was not saved: %q", saved.LLM.Model)
	}
}

func TestSavingAKeyReplacesIt(t *testing.T) {
	service, path := settingsService(t)

	current, fixtureErr := service.Get()
	if fixtureErr != nil {
		t.Fatal(fixtureErr)
	}
	if _, err := service.Save(current, "  new-key  ", ""); err != nil {
		t.Fatalf("unexpected Go error: %v", err)
	}

	saved, fixtureErr := config.Load(path)
	if fixtureErr != nil {
		t.Fatal(fixtureErr)
	}
	if saved.LLM.APIKey != "new-key" {
		t.Fatalf("expected the key to be replaced and trimmed, got %q", saved.LLM.APIKey)
	}
}

// Settings a startup would refuse must be refused here, or the app would
// break on next launch with no way back through the screen that broke it.
func TestInvalidSettingsAreRefused(t *testing.T) {
	service, path := settingsService(t)

	current, fixtureErr := service.Get()
	if fixtureErr != nil {
		t.Fatal(fixtureErr)
	}
	current.BaseURL = ""
	result, err := service.Save(current, "", "")
	if err != nil {
		t.Fatalf("unexpected Go error: %v", err)
	}
	if result.Error == nil || result.Error.Code != "settings_invalid" {
		t.Fatalf("expected settings_invalid, got %+v", result)
	}
	if saved, fixtureErr := config.Load(path); fixtureErr != nil {
		t.Fatal(fixtureErr)
	} else if saved.LLM.BaseURL == "" {
		t.Error("the refused settings were written anyway")
	}
}

// The endpoint applies at once, because a user correcting a key should find
// out immediately whether that was the problem. The DAW connection cannot,
// and saying so beats a screen that disagrees with the app.
func TestSettingsCanBeSavedOverABrokenFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte("{ not json"), 0o600); err != nil {
		t.Fatalf("could not write the broken file: %v", err)
	}
	service := NewSettingsService(path, agent.NewOrchestrator(agent.Config{}, nil), agent.NewOrchestrator(agent.Config{}, nil), nil)

	result, err := service.Save(Settings{
		BaseURL: "http://localhost:11434/v1", Model: "m",
		DAWBackend: "flstudio",
	}, "key", "")
	if err != nil {
		t.Fatalf("unexpected Go error: %v", err)
	}
	if !result.Saved {
		t.Fatalf("expected the save to succeed, got %+v", result)
	}
}

// A preference that does not survive a restart is not a preference. This one
// lived only in memory until it was noticed.
func TestPreferencesSurviveAReload(t *testing.T) {
	service, path := settingsService(t)

	current, fixtureErr := service.Get()
	if fixtureErr != nil {
		t.Fatal(fixtureErr)
	}
	current.PreviewByDefault = true
	current.Theme = "light"
	if _, err := service.Save(current, "", ""); err != nil {
		t.Fatalf("unexpected Go error: %v", err)
	}

	// A fresh service, as a restart would build.
	reloaded := NewSettingsService(path, agent.NewOrchestrator(agent.Config{}, nil), agent.NewOrchestrator(agent.Config{}, nil), nil)
	settings, fixtureErr := reloaded.Get()
	if fixtureErr != nil {
		t.Fatal(fixtureErr)
	}

	if !settings.PreviewByDefault {
		t.Error("the preview preference was lost")
	}
	if settings.Theme != "light" {
		t.Errorf("expected the theme to be kept, got %q", settings.Theme)
	}
}

// An unknown theme is not worth failing a save over, and a config written
// before themes existed must still load.
func TestAnUnsetThemeMeansSystem(t *testing.T) {
	service, _ := settingsService(t)

	current, fixtureErr := service.Get()
	if fixtureErr != nil {
		t.Fatal(fixtureErr)
	}
	if current.Theme != "system" {
		t.Fatalf("expected system, got %q", current.Theme)
	}

	current.Theme = "nonsense"
	if _, err := service.Save(current, "", ""); err != nil {
		t.Fatalf("unexpected Go error: %v", err)
	}
	settings, fixtureErr := service.Get()
	if fixtureErr != nil {
		t.Fatal(fixtureErr)
	}
	if settings.Theme != "system" {
		t.Fatalf("expected the unknown theme to fall back, got %q", settings.Theme)
	}
}

// The search key follows the model key's rules: never sent out, kept when
// the save leaves it blank, and applied at once through the hook.
func TestSearchSettingsKeepTheKeyAndApply(t *testing.T) {
	service, _ := settingsService(t)
	var applied []search.Provider
	service.applySearch = func(p search.Provider) { applied = append(applied, p) }

	current, fixtureErr := service.Get()
	if fixtureErr != nil {
		t.Fatal(fixtureErr)
	}
	current.SearchProvider = "brave"
	if result, fixtureErr := service.Save(current, "", "brave-key"); fixtureErr != nil {
		t.Fatal(fixtureErr)
	} else if !result.Saved {
		t.Fatalf("expected the save to succeed, got %+v", result)
	}
	shown, fixtureErr := service.Get()
	if fixtureErr != nil {
		t.Fatal(fixtureErr)
	}
	if !shown.SearchKeySet || shown.SearchProvider != "brave" {
		t.Fatalf("expected the provider and a set key, got %+v", shown)
	}
	if len(applied) != 1 || applied[0] == nil {
		t.Fatalf("expected a provider applied once, got %v", applied)
	}

	// Saving again with a blank key keeps the old one.
	if result, fixtureErr := service.Save(shown, "", ""); fixtureErr != nil {
		t.Fatal(fixtureErr)
	} else if !result.Saved {
		t.Fatalf("expected the save to succeed, got %+v", result)
	}
	if again, fixtureErr := service.Get(); fixtureErr != nil {
		t.Fatal(fixtureErr)
	} else if !again.SearchKeySet {
		t.Fatal("a blank key on save must keep the existing one")
	}

	// Turning the provider off drops everything, and applies nil.
	shown.SearchProvider = ""
	if _, err := service.Save(shown, "", ""); err != nil {
		t.Fatal(err)
	}
	if off, fixtureErr := service.Get(); fixtureErr != nil {
		t.Fatal(fixtureErr)
	} else if off.SearchKeySet || off.SearchProvider != "" {
		t.Fatalf("expected search off, got %+v", off)
	}
	if applied[len(applied)-1] != nil {
		t.Fatal("turning search off should apply no provider")
	}
}

// A saved key can be removed without being replaced, since a person whose
// key was revoked, or who cannot make another, must still be able to get
// rid of it. Typing a new key at the same time wins over dropping.
func TestSaveCanDropAKeyOnPurpose(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := config.Save(path, config.Config{
		LLM:    config.LLM{BaseURL: "http://localhost:11434/v1", APIKey: "secret-key", Model: "m"},
		DAW:    config.DAW{Backend: "flstudio"},
		Search: config.Search{Provider: "brave", APIKey: "search-key"},
	}); err != nil {
		t.Fatal(err)
	}
	svc := NewSettingsService(path, agent.NewOrchestrator(agent.Config{}, nil), agent.NewOrchestrator(agent.Config{}, nil), nil)
	current, fixtureErr := svc.Get()
	if fixtureErr != nil {
		t.Fatal(fixtureErr)
	}
	current.DropAPIKey, current.DropSearchKey = true, true
	if r, fixtureErr := svc.Save(current, "", ""); fixtureErr != nil {
		t.Fatal(fixtureErr)
	} else if r.Error != nil {
		t.Fatal(r.Error.Message)
	}
	saved, fixtureErr := config.Load(path)
	if fixtureErr != nil {
		t.Fatal(fixtureErr)
	}
	if saved.LLM.APIKey != "" || saved.Search.APIKey != "" {
		t.Fatalf("keys still there: %q %q", saved.LLM.APIKey, saved.Search.APIKey)
	}
	if after, fixtureErr := svc.Get(); fixtureErr != nil {
		t.Fatal(fixtureErr)
	} else if after.APIKeySet || after.SearchKeySet || after.SearchProvider != "" {
		t.Fatalf("the screen still believes a key is set, or search stayed on without one: %+v", after)
	}
	current.DropAPIKey = true
	if _, err := svc.Save(current, "fresh-key", ""); err != nil {
		t.Fatal(err)
	}
	if saved, fixtureErr := config.Load(path); fixtureErr != nil {
		t.Fatal(fixtureErr)
	} else if saved.LLM.APIKey != "fresh-key" {
		t.Fatalf("a new key typed alongside wins, got %q", saved.LLM.APIKey)
	}
}
