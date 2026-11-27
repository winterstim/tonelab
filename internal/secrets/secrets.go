// Package secrets keeps API keys in the operating system's credential store,
// so the settings file never holds them in plain text.
package secrets

import (
	"errors"
	"os"
	"sync"
	"testing"
)

// ErrNotFound means no key is stored under that name.
var ErrNotFound = errors.New("secrets: not found")

// ErrUnsupported means this platform has no credential store wired in.
var ErrUnsupported = errors.New("secrets: no credential store on this platform")

// Store reads and writes named secrets.
type Store interface {
	Get(name string) (string, error)
	Set(name, value string) error
	Delete(name string) error
}

// Default is the platform store. Under `go test` it is an in-memory store,
// so no test ever reads or writes the real keychain (and no test binary
// triggers a keychain password prompt).
var Default Store = defaultStore()

// KeychainEnv set to "off" keeps keys in memory only. Tests that run the
// built binary set it: each `go run` is a new build, so the real keychain
// asked for the password on every test run.
const KeychainEnv = "TONELAB_KEYCHAIN"

func defaultStore() Store {
	if testing.Testing() || os.Getenv(KeychainEnv) == "off" {
		return NewMemory()
	}
	return NewCached(platformStore())
}

// cached remembers what one process has read. The settings screen loads
// the file several times, and each keychain read can ask for the password.
type cached struct {
	inner Store
	mu    sync.Mutex
	vals  map[string]string
	errs  map[string]error
}

// NewCached wraps a store so each name is read from it at most once per
// process; writes and deletes go through and update the cache.
func NewCached(inner Store) Store {
	return &cached{inner: inner, vals: map[string]string{}, errs: map[string]error{}}
}

func (c *cached) Get(name string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if v, ok := c.vals[name]; ok {
		return v, nil
	}
	if err, ok := c.errs[name]; ok {
		return "", err
	}
	v, err := c.inner.Get(name)
	switch {
	case err == nil:
		c.vals[name] = v
	case errors.Is(err, ErrNotFound), errors.Is(err, ErrUnsupported):
		c.errs[name] = err
	}
	return v, err
}

func (c *cached) Set(name, value string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if v, ok := c.vals[name]; ok && v == value {
		return nil
	}
	if err := c.inner.Set(name, value); err != nil {
		return err
	}
	c.vals[name] = value
	delete(c.errs, name)
	return nil
}

func (c *cached) Delete(name string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.inner.Delete(name); err != nil {
		return err
	}
	delete(c.vals, name)
	c.errs[name] = ErrNotFound
	return nil
}

// Lookup returns the key from the environment variable if set, else from the
// store. An empty result with a nil error means no key, which is valid for a
// local model.
func Lookup(name, envVar string) (string, error) {
	if v := os.Getenv(envVar); v != "" {
		return v, nil
	}
	v, err := Default.Get(name)
	if errors.Is(err, ErrNotFound) || errors.Is(err, ErrUnsupported) {
		return "", nil
	}
	return v, err
}

type memory map[string]string

// NewMemory is an in-process store for tests.
func NewMemory() Store { return memory{} }

func (m memory) Get(name string) (string, error) {
	v, ok := m[name]
	if !ok {
		return "", ErrNotFound
	}
	return v, nil
}
func (m memory) Set(name, value string) error { m[name] = value; return nil }
func (m memory) Delete(name string) error     { delete(m, name); return nil }
