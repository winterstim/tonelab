package dawtest

import (
	"errors"
	"testing"
	"time"

	"github.com/winterstim/tonelab/internal/daw"
)

// AssertPluginControlContract verifies PluginControlClient behavior shared across
// real and simulated backends.
func AssertPluginControlContract(t *testing.T, client daw.PluginControlClient) {
	t.Helper()
	const timeout = 2 * time.Second
	fxTarget := daw.PluginTarget{Track: 1, FX: 1}
	count, err := client.PluginPresetCount(fxTarget, timeout)
	if err != nil || count < 0 {
		t.Fatalf("preset count: %d, err=%v", count, err)
	}
	if err := client.StepPluginPreset(fxTarget, 1); err != nil {
		t.Fatal(err)
	}
	if err := client.StepPluginPreset(fxTarget, -1); err != nil {
		t.Fatal(err)
	}
	if err := client.SetPluginWindow(fxTarget, true); err != nil {
		t.Fatal(err)
	}
	assertMixerFXHideUnsupported(t, client)
	chTarget := daw.PluginTarget{Channel: 1}
	if err := client.SetPluginWindow(chTarget, true); err != nil {
		t.Fatal(err)
	}
	if err := client.SetPluginWindow(chTarget, false); err != nil {
		t.Fatal(err)
	}
}

func assertMixerFXHideUnsupported(t *testing.T, client daw.PluginControlClient) {
	t.Helper()
	sawUnsupported := false
	for fx := 1; fx <= 3; fx++ {
		err := client.SetPluginWindow(daw.PluginTarget{Track: 1, FX: fx}, false)
		if err != nil {
			if errors.Is(err, daw.ErrUnsupportedPluginWindow) {
				sawUnsupported = true
				break
			}
			t.Fatalf("unexpected error hiding track 1 fx %d: %v", fx, err)
		}
	}
	if !sawUnsupported {
		t.Fatal("expected ErrUnsupportedPluginWindow on at least one mixer FX slot")
	}
}
