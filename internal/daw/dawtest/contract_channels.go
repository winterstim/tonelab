package dawtest

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/winterstim/tonelab/internal/daw"
)

// AssertChannelContract verifies ChannelClient behavior shared across real and
// simulated backends.
func AssertChannelContract(t *testing.T, client daw.ChannelClient) {
	t.Helper()
	const timeout = 2 * time.Second

	t.Run("rejects invalid channel and ranges", func(t *testing.T) {
		assertChannelValidation(t, client, timeout)
	})

	t.Run("reads and writes channel properties and steps", func(t *testing.T) {
		assertChannelRoundTrip(t, client, timeout)
	})
}

func assertChannelValidation(t *testing.T, client daw.ChannelClient, timeout time.Duration) {
	t.Helper()
	if _, err := client.Channel(0, timeout); !errors.Is(err, daw.ErrInvalidChannel) {
		t.Fatalf("channel 0: expected ErrInvalidChannel, got %v", err)
	}
	if err := client.SetChannelVolume(1, 1.5); !errors.Is(err, daw.ErrValueOutOfRange) {
		t.Fatalf("volume 1.5: expected ErrValueOutOfRange, got %v", err)
	}
	if err := client.SetChannelPan(1, -0.1); !errors.Is(err, daw.ErrValueOutOfRange) {
		t.Fatalf("pan -0.1: expected ErrValueOutOfRange, got %v", err)
	}
	if err := client.SetChannelPitch(1, 2.0, false); !errors.Is(err, daw.ErrValueOutOfRange) {
		t.Fatalf("pitch 2.0: expected ErrValueOutOfRange, got %v", err)
	}
	if err := client.SetChannelColor(1, "not-hex"); !errors.Is(err, daw.ErrValueOutOfRange) {
		t.Fatalf("invalid color: expected ErrValueOutOfRange, got %v", err)
	}
	if err := client.SetChannelTargetTrack(1, -1); !errors.Is(err, daw.ErrInvalidTrack) {
		t.Fatalf("target track -1: expected ErrInvalidTrack, got %v", err)
	}
	if err := client.SetChannelSteps(1, 0, []daw.StepBit{{Step: 0, On: true}}); !errors.Is(err, daw.ErrInvalidStep) {
		t.Fatalf("step 0: expected ErrInvalidStep, got %v", err)
	}
}

func assertChannelRoundTrip(t *testing.T, client daw.ChannelClient, timeout time.Duration) {
	t.Helper()
	list, err := client.Channels(timeout)
	if err != nil || len(list) == 0 {
		t.Fatalf("channels: %v, len=%d", err, len(list))
	}
	orig := list[0]
	for _, fn := range []func() error{
		func() error { return client.SetChannelName(1, "Lead Synth") },
		func() error { return client.SetChannelColor(1, "#336699") },
		func() error { return client.SetChannelTargetTrack(1, 1) },
		func() error { return client.SetChannelVolume(1, 0.42) },
		func() error { return client.SetChannelPan(1, 0.75) },
		func() error { return client.SetChannelPitch(1, 0.25, false) },
		func() error { return client.SetChannelMute(1, true) },
		func() error { return client.SetChannelSolo(1, true) },
		func() error { return client.SetChannelSelected(1, true, true) },
	} {
		if err := fn(); err != nil {
			t.Fatal(err)
		}
	}
	got, err := client.Channel(1, timeout)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Lead Synth" || got.Color != "#336699" || got.TargetTrack != 1 ||
		math.Abs(got.Volume-0.42) > 1e-6 || math.Abs(got.Pan-0.75) > 1e-6 ||
		math.Abs(got.Pitch-0.25) > 1e-6 || !got.Muted || !got.Soloed || !got.Selected {
		t.Fatalf("unexpected channel state: %+v", got)
	}
	assertChannelStepsContract(t, client, timeout)
	_ = client.SetChannelName(1, orig.Name) //nolint:errcheck // Best-effort cleanup for shared fixtures.
}

func assertChannelStepsContract(t *testing.T, client daw.ChannelClient, timeout time.Duration) {
	t.Helper()
	if err := client.SetChannelSteps(1, 1, []daw.StepBit{{Step: 1, On: true}, {Step: 5, On: true}}); err != nil {
		t.Fatal(err)
	}
	grid, err := client.ChannelSteps(1, 1, 8, timeout)
	if err != nil || len(grid.Steps) != 8 || !grid.Steps[0].On || grid.Steps[1].On || !grid.Steps[4].On {
		t.Fatalf("unexpected step grid: %+v, err=%v", grid, err)
	}
	if err := client.QuickQuantizeChannel(1, true); err != nil {
		t.Fatal(err)
	}
	vis := true
	if err := client.ShowChannelEditor(1, &vis); err != nil {
		t.Fatal(err)
	}
}
