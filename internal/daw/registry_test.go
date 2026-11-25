package daw_test

import (
	"testing"

	"github.com/winterstim/tonelab/internal/daw"
)

// A mistyped config value must not produce a nil client that fails later,
// somewhere unrelated.
func TestNewRejectsUnknownBackend(t *testing.T) {
	client, err := daw.New("protools", nil)

	if err == nil {
		t.Fatal("expected an error naming an unregistered backend, got nil")
	}
	if client != nil {
		t.Fatalf("expected no client alongside the error, got %#v", client)
	}
}

// A settings UI reads this to offer choices, so it must not drift from what
// New actually accepts.
func TestBackendsListsWhatCanBeSelected(t *testing.T) {
	names := daw.Backends()

	if len(names) == 0 {
		t.Fatal("expected at least one registered backend")
	}
	for _, name := range names {
		if _, err := daw.New(name, nil); err != nil {
			t.Errorf("Backends listed %q but its constructor rejected it: %v", name, err)
		}
	}
}
