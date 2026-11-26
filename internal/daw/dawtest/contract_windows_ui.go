package dawtest

import (
	"errors"
	"testing"
	"time"

	"github.com/winterstim/tonelab/internal/daw"
)

// AssertWindowContract verifies WindowClient behavior shared across real and
// simulated backends.
func AssertWindowContract(t *testing.T, client daw.WindowClient) {
	t.Helper()
	const timeout = 2 * time.Second

	if err := client.ShowWindow("not-a-window"); !errors.Is(err, daw.ErrInvalidWindow) {
		t.Fatalf("invalid window: expected ErrInvalidWindow, got %v", err)
	}
	if err := client.ShowWindow("piano_roll"); err != nil {
		t.Fatal(err)
	}
	if err := client.FocusWindow("playlist"); err != nil {
		t.Fatal(err)
	}
	if err := client.HideWindow("browser"); err != nil {
		t.Fatal(err)
	}
	if err := client.SetHintMsg("Tonelab ready"); err != nil {
		t.Fatal(err)
	}
	list, err := client.Windows(timeout)
	if err != nil || len(list) != 5 {
		t.Fatalf("windows: %+v, err=%v", list, err)
	}
	byName := map[string]daw.WindowInfo{}
	for _, w := range list {
		byName[w.Name] = w
	}
	if !byName["piano_roll"].Visible || !byName["playlist"].Focused || byName["browser"].Visible {
		t.Fatalf("unexpected window states: %+v", byName)
	}
}
