// Package secrets keeps API keys in the operating system's credential store,
// so the settings file never holds them in plain text.
package secrets

import (
	"errors"
	"os"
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

func defaultStore() Store {
	if testing.Testing() {
		return NewMemory()
	}
	return platformStore()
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
