package dawtest

import (
	"errors"
	"testing"
	"time"

	"github.com/winterstim/tonelab/internal/daw"
)

// AssertPatternContract verifies PatternClient behavior shared across real and
// simulated backends.
func AssertPatternContract(t *testing.T, client daw.PatternClient) {
	t.Helper()
	const timeout = 2 * time.Second

	if _, err := client.Pattern(0, timeout); !errors.Is(err, daw.ErrInvalidPattern) {
		t.Fatalf("pattern 0: expected ErrInvalidPattern, got %v", err)
	}
	if err := client.SetPatternColor(1, "bad"); !errors.Is(err, daw.ErrValueOutOfRange) {
		t.Fatalf("invalid pattern color: expected ErrValueOutOfRange, got %v", err)
	}
	pats, err := client.Patterns(timeout)
	if err != nil || len(pats) == 0 {
		t.Fatalf("patterns: %v, len=%d", err, len(pats))
	}
	if err := client.RenamePattern(1, "Intro"); err != nil {
		t.Fatal(err)
	}
	if err := client.SetPatternColor(1, "#224466"); err != nil {
		t.Fatal(err)
	}
	got, err := client.Pattern(1, timeout)
	if err != nil || got.Name != "Intro" || got.Color != "#224466" {
		t.Fatalf("unexpected pattern: %+v, err=%v", got, err)
	}
	created, err := client.CreatePattern("Verse")
	if err != nil || created.Name != "Verse" || !created.Active {
		t.Fatalf("create pattern: %+v, err=%v", created, err)
	}
	cloned, err := client.ClonePattern(1)
	if err != nil || !cloned.Active {
		t.Fatalf("clone pattern: %+v, err=%v", cloned, err)
	}
	if err := client.JumpToPattern(1); err != nil {
		t.Fatal(err)
	}
	_ = client.RenamePattern(1, pats[0].Name) //nolint:errcheck // Cleanup.
}
