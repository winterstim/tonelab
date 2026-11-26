package secrets

import (
	"errors"
	"os"
	"testing"
)

// Touches the real login keychain, so it only runs when asked.
func TestKeychainRoundTrip(t *testing.T) {
	if os.Getenv("TONELAB_KEYCHAIN_TEST") == "" {
		t.Skip("set TONELAB_KEYCHAIN_TEST=1 to run against the login keychain")
	}
	k := keychain{}
	name := "test-roundtrip"
	defer func() {
		if err := k.Delete(name); err != nil {
			t.Error(err)
		}
	}()
	if err := k.Set(name, "one"); err != nil {
		t.Fatal(err)
	}
	if err := k.Set(name, "two"); err != nil {
		t.Fatal(err)
	}
	if got, err := k.Get(name); err != nil || got != "two" {
		t.Fatalf("got %q, %v", got, err)
	}
	if err := k.Delete(name); err != nil {
		t.Fatal(err)
	}
	if _, err := k.Get(name); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected not found, got %v", err)
	}
}
