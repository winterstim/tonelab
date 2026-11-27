// Package config reads the settings a user supplies by hand. There is no
// settings UI yet, so the file is the interface: every error names the file
// and the field, because nothing else will tell them what to fix.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/winterstim/tonelab/internal/agent"
	"github.com/winterstim/tonelab/internal/daw"
	"github.com/winterstim/tonelab/internal/search"
	"github.com/winterstim/tonelab/internal/secrets"
)

// LLM points at any OpenAI-compatible endpoint, which is what lets a cloud key
// and a local runtime share one code path.
type LLM struct {
	BaseURL string `json:"base_url"`
	// Empty is valid: a local runtime usually wants no key at all.
	APIKey string `json:"api_key,omitempty"`
	Model  string `json:"model"`
}

// DAW is where to reach the DAW, and which backend speaks to it. Held here
// rather than compiled in, so choosing a DAW stays configuration.
type DAW struct {
	Backend string `json:"backend"`
}

// UI holds what the person prefers rather than what the machine requires.
// Stored with the rest so a preference survives a restart, which is the whole
// point of one.
type UI struct {
	// Theme is light, dark, or system. Empty means system, so a config
	// written before this existed still loads.
	Theme string `json:"theme,omitempty"`

	// PreviewByDefault decides whether commands are proposed before they run.
	// A safety choice that belongs to the user: some want to see every change
	// first, some want the tool to get on with it.
	PreviewByDefault bool `json:"preview_by_default"`
}

// Search is optional. Empty provider means the agent has no web access,
// which is a valid state rather than a misconfiguration.
type Search struct {
	Provider string `json:"provider,omitempty"`
	APIKey   string `json:"api_key,omitempty"`
	BaseURL  string `json:"base_url,omitempty"`
}

// Agent configures how the agent exposes DAW operations to the model.
type Agent struct {
	// Mode is "tools" (default when empty) or "code".
	Mode string `json:"mode,omitempty"`
}

// Config contains persisted DAW, model, and search settings.
type Config struct {
	LLM    LLM                    `json:"llm"`
	DAW    DAW                    `json:"daw"`
	UI     UI                     `json:"ui"`
	Search Search                 `json:"search"`
	Agent  Agent                  `json:"agent,omitempty"`
	Prices map[string]agent.Price `json:"prices,omitempty"`

	llmKeyFromEnv, searchKeyFromEnv bool
}

// String masks the key. The likeliest way to leak a secret is a log line
// written without thinking, so the printable form simply cannot carry it.
func (c Config) String() string {
	key := "not set"
	if c.LLM.APIKey != "" {
		key = "set"
	}
	searchKey := "not set"
	if c.Search.APIKey != "" {
		searchKey = "set"
	}
	return fmt.Sprintf("llm{base_url:%s model:%s api_key:%s} daw{backend:%s} search{provider:%q api_key:%s}",
		c.LLM.BaseURL, c.LLM.Model, key,
		c.DAW.Backend,
		c.Search.Provider, searchKey)
}

// LocalLLM returns the configuration for a local model endpoint.
func LocalLLM() LLM {
	return LLM{BaseURL: "http://localhost:11434/v1", Model: "qwen2.5"}
}

// SearchConfig returns search settings after applying defaults.
func (c Config) SearchConfig() search.Config {
	return search.Config{Provider: c.Search.Provider, APIKey: c.Search.APIKey, BaseURL: c.Search.BaseURL}
}

// Path is where the file lives when the user has not said otherwise.
// TONELAB_CONFIG points at another file, the same way the live test
// suites are pointed at one, so a second DAW can be run without editing
// the first's settings.
func Path() (string, error) {
	if path := os.Getenv("TONELAB_CONFIG"); path != "" {
		return path, nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("config: no user config directory: %w", err)
	}
	return filepath.Join(dir, "tonelab", "config.json"), nil
}

// Load reads and validates the file. A missing file is a first run rather than
// a fault, so a template is written and the user is pointed at it: an error
// about a path they have never seen is a dead end.
func Load(path string) (Config, error) { return load(path, true) }

// LoadWithoutKeys is Load for a process that never calls the model or the
// search service itself, such as the MCP server, whose host brings the
// model. It leaves the credential store alone, so starting it never asks
// for the keychain password.
func LoadWithoutKeys(path string) (Config, error) { return load(path, false) }

func load(path string, withKeys bool) (Config, error) {
	body, err := os.ReadFile(path) // #nosec G304 -- The local operator may select a config file outside the default directory.
	if errors.Is(err, os.ErrNotExist) {
		if writeErr := writeTemplate(path); writeErr != nil {
			return Config{}, fmt.Errorf("config: %s does not exist and could not be created: %w", path, writeErr)
		}
		return Config{}, &FirstRunError{Path: path}
	}
	if err != nil {
		return Config{}, fmt.Errorf("config: could not read %s: %w", path, err)
	}

	var loaded Config
	if err := json.Unmarshal(body, &loaded); err != nil {
		return Config{}, fmt.Errorf("config: %s is not valid JSON: %w", path, err)
	}
	if loaded.DAW.Backend == "" || loaded.DAW.Backend == "reaper" || loaded.DAW.Backend == "ableton" {
		loaded.DAW.Backend = "flstudio"
	}
	// Settings written by the hosted edition name its own search service,
	// which this build no longer has. Turn search off rather than refuse to
	// start: the DAW tools do not need it.
	if loaded.Search.Provider != "" && !slices.Contains(search.Providers(), loaded.Search.Provider) {
		loaded.Search = Search{}
	}
	if err := loaded.resolveKeys(path, withKeys); err != nil {
		return Config{}, fmt.Errorf("config: %w", err)
	}
	if err := loaded.validate(); err != nil {
		return Config{}, fmt.Errorf("config: %s: %w", path, err)
	}
	return loaded, nil
}

// Key names in the credential store and the environment variables that
// override them.
const (
	llmKeyName    = "llm-api-key"
	searchKeyName = "search-api-key"
	LLMKeyEnv     = "TONELAB_API_KEY"
	SearchKeyEnv  = "TONELAB_SEARCH_API_KEY"
)

// resolveKeys moves keys an older version left in the file into the
// credential store, then, if asked, fills the keys from the store.
func (c *Config) resolveKeys(path string, withKeys bool) error {
	if c.LLM.APIKey != "" || c.Search.APIKey != "" {
		if err := migrateKeys(path, *c); err != nil {
			return err
		}
	}
	if !withKeys {
		return nil
	}
	return c.fillKeys()
}

func (c *Config) fillKeys() error {
	if c.LLM.APIKey == "" {
		c.llmKeyFromEnv = os.Getenv(LLMKeyEnv) != ""
		k, err := secrets.Lookup(llmKeyName, LLMKeyEnv)
		if err != nil {
			return err
		}
		c.LLM.APIKey = k
	}
	if c.Search.APIKey == "" {
		c.searchKeyFromEnv = os.Getenv(SearchKeyEnv) != ""
		k, err := secrets.Lookup(searchKeyName, SearchKeyEnv)
		if err != nil {
			return err
		}
		c.Search.APIKey = k
	}
	return nil
}

// migrateKeys moves keys an older version left in the file into the
// credential store, then rewrites the file without them.
func migrateKeys(path string, c Config) error {
	for name, value := range map[string]string{llmKeyName: c.LLM.APIKey, searchKeyName: c.Search.APIKey} {
		if value == "" {
			continue
		}
		if err := secrets.Default.Set(name, value); errors.Is(err, secrets.ErrUnsupported) {
			return nil
		} else if err != nil {
			return err
		}
	}
	c.LLM.APIKey, c.Search.APIKey = "", ""
	return writeFile(path, c)
}

// storeKeys makes the credential store match the settings: a key is saved,
// an empty key is removed. A key that came from an environment variable is
// left alone, so it never ends up stored by accident.
func storeKeys(c Config) error {
	keys := []struct {
		name, value string
		fromEnv     bool
	}{{llmKeyName, c.LLM.APIKey, c.llmKeyFromEnv}, {searchKeyName, c.Search.APIKey, c.searchKeyFromEnv}}
	for _, k := range keys {
		if k.fromEnv {
			continue
		}
		var err error
		if k.value == "" {
			err = secrets.Default.Delete(k.name)
		} else {
			err = secrets.Default.Set(k.name, k.value)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// FirstRunError is Load having just written the template. The window and
// the chat need the user's own endpoint and stop here; an MCP server, whose
// host brings the model, can run on the template as it stands.
type FirstRunError struct{ Path string }

func (e *FirstRunError) Error() string {
	return fmt.Sprintf("config: wrote a template to %s, fill it in and start again", e.Path)
}

// LoadOrTemplate is Load for a caller that can run on the template, and
// says whether it had to write one. Something whose host brings the model,
// such as the MCP server, starts at once rather than sending the person to
// edit a file first.
func LoadOrTemplate(path string) (settings Config, wrote bool, err error) {
	return loadOrTemplate(path, true)
}

// LoadOrTemplateWithoutKeys is LoadOrTemplate that, like LoadWithoutKeys,
// never reads the credential store.
func LoadOrTemplateWithoutKeys(path string) (settings Config, wrote bool, err error) {
	return loadOrTemplate(path, false)
}

func loadOrTemplate(path string, withKeys bool) (settings Config, wrote bool, err error) {
	settings, err = load(path, withKeys)
	var first *FirstRunError
	if errors.As(err, &first) {
		settings, err = load(path, withKeys)
		return settings, err == nil, err
	}
	return settings, false, err
}

// WritePrivate writes a file only its owner can read, as the settings are
// written, for other secrets kept beside them.
func WritePrivate(path string, body []byte) error { return writePrivate(path, body) }

// validate reports the first thing to fix, naming the JSON field rather than
// the Go one, since the field name is what the user sees.
func (c Config) validate() error {
	switch {
	case c.LLM.BaseURL == "":
		return errors.New("llm.base_url is required, for example http://localhost:11434/v1")
	case c.LLM.Model == "":
		return errors.New("llm.model is required, the model name the endpoint expects")
	case c.UI.Theme != "" && c.UI.Theme != "light" && c.UI.Theme != "dark" && c.UI.Theme != "system":
		return fmt.Errorf("ui.theme %q is not one of: light, dark, system", c.UI.Theme)
	case c.Agent.Mode != "" && c.Agent.Mode != agent.ModeTools && c.Agent.Mode != agent.ModeCode:
		return fmt.Errorf("agent.mode %q is not one of: %s, %s", c.Agent.Mode, agent.ModeTools, agent.ModeCode)
	}
	for model, price := range c.Prices {
		if price.Input < 0 || price.Cached < 0 || price.Output < 0 {
			return fmt.Errorf("prices.%s must not contain negative prices", model)
		}
	}
	if c.Search.Provider != "" {
		if _, err := search.New(c.SearchConfig()); err != nil {
			return err
		}
	}

	// Checked against the registry rather than a list here, so a new backend
	// becomes selectable without touching this file.
	for _, name := range daw.Backends() {
		if name == c.DAW.Backend {
			return nil
		}
	}
	return fmt.Errorf("daw.backend %q is not one of: %s", c.DAW.Backend, strings.Join(daw.Backends(), ", "))
}

// Save writes settings back, validating first so a settings screen cannot
// leave the file in a state the next startup refuses to read.
//
// Written whole rather than merged: the file is small, and a partial write is
// how a config ends up in a state nobody wrote on purpose.
func Save(path string, settings Config) error {
	if err := settings.validate(); err != nil {
		return fmt.Errorf("config: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("config: could not create %s: %w", filepath.Dir(path), err)
	}

	onDisk := settings
	switch err := storeKeys(settings); {
	case err == nil:
		onDisk.LLM.APIKey, onDisk.Search.APIKey = "", ""
	case errors.Is(err, secrets.ErrUnsupported):
		// No credential store: the file, readable only by its owner, is the fallback.
	default:
		return fmt.Errorf("config: %w", err)
	}
	return writeFile(path, onDisk)
}

func writeFile(path string, onDisk Config) error {
	body, err := json.MarshalIndent(onDisk, "", "  ")
	if err != nil {
		return fmt.Errorf("config: could not encode settings: %w", err)
	}

	// Written beside the target and renamed, so an interrupted save leaves
	// the previous settings rather than half of the new ones.
	temporary := path + ".new"
	if err := writePrivate(temporary, append(body, '\n')); err != nil {
		return fmt.Errorf("config: could not write %s: %w", temporary, err)
	}
	if err := os.Rename(temporary, path); err != nil {
		return fmt.Errorf("config: could not replace %s: %w", path, err)
	}
	return nil
}

// writeTemplate leaves a file the user can edit rather than one they must
// invent, with the local-runtime case filled in since it needs no account.
func writeTemplate(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}

	// The key itself is never written here; see the comment in the file.
	template := Config{
		LLM: LocalLLM(),
		DAW: DAW{Backend: "flstudio"},
		UI:  UI{Theme: "system"},
	}
	body, err := json.MarshalIndent(template, "", "  ")
	if err != nil {
		return err
	}

	return writePrivate(path, append(body, '\n'))
}
