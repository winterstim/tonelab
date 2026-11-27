package secrets

import (
	"errors"
	"testing"
)

type countingStore struct {
	Store
	gets int
}

func (c *countingStore) Get(name string) (string, error) {
	c.gets++
	return c.Store.Get(name)
}

// Each keychain read can show a password prompt, so a process must read a
// key from the store once, however often the settings are loaded.
func TestCachedStoreReadsEachKeyOnce(t *testing.T) {
	t.Parallel()
	inner := &countingStore{Store: NewMemory()}
	if err := inner.Set("llm", "k1"); err != nil {
		t.Fatal(err)
	}
	store := NewCached(inner)
	for range 3 {
		if v, err := store.Get("llm"); err != nil || v != "k1" {
			t.Fatalf("got %q, %v", v, err)
		}
		if _, err := store.Get("search"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("missing key: %v", err)
		}
	}
	if inner.gets != 2 {
		t.Fatalf("store read %d times, want 2 (one per key)", inner.gets)
	}
	if err := store.Set("llm", "k2"); err != nil {
		t.Fatal(err)
	}
	if v, err := store.Get("llm"); err != nil || v != "k2" {
		t.Fatalf("after Set got %q, %v; want k2", v, err)
	}
	if err := store.Delete("llm"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Get("llm"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after Delete: %v", err)
	}
}
