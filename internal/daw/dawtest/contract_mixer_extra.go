package dawtest

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/winterstim/tonelab/internal/daw"
)

// AssertMixerExtraContract verifies MixerExtraClient behavior shared across real
// and simulated backends.
func AssertMixerExtraContract(t *testing.T, client daw.MixerExtraClient) {
	t.Helper()
	const timeout = 2 * time.Second

	assertMixerExtraValidation(t, client, timeout)
	orig, err := client.MixerTrackInfo(1, timeout)
	if err != nil {
		t.Fatal(err)
	}
	for _, fn := range []func() error{
		func() error { return client.SetTrackName(1, "Lead Bus") },
		func() error { return client.SetTrackColor(1, "#4488CC") },
		func() error { return client.SetTrackArmed(1, true) },
		func() error { return client.SetTrackStereoSep(1, 0.35) },
		func() error { return client.SetTrackPolarity(1, true) },
		func() error { return client.SetTrackSwapChannels(1, true) },
		func() error { return client.SetTrackSlotsEnabled(1, false) },
	} {
		if err := fn(); err != nil {
			t.Fatal(err)
		}
	}
	got, err := client.MixerTrackInfo(1, timeout)
	if err != nil || got.Name != "Lead Bus" || got.Color != "#4488CC" || !got.Armed ||
		math.Abs(got.StereoSep-0.35) > 1e-6 || !got.PolarityReversed || !got.SwapChannels || got.SlotsEnabled {
		t.Fatalf("unexpected mixer info: %+v, err=%v", got, err)
	}
	gain := 0.72
	if err := client.SetMixerEQ(1, 2, &gain, nil, nil); err != nil {
		t.Fatal(err)
	}
	eq, err := client.MixerEQ(1, timeout)
	if err != nil || len(eq) != 3 || math.Abs(eq[1].Gain-0.72) > 1e-6 {
		t.Fatalf("unexpected mixer EQ: %+v, err=%v", eq, err)
	}
	if err := client.LinkTrackToChannel(1, 1); err != nil {
		t.Fatal(err)
	}
	_ = client.SetTrackName(1, orig.Name) //nolint:errcheck // Cleanup.
}

func assertMixerExtraValidation(t *testing.T, client daw.MixerExtraClient, timeout time.Duration) {
	t.Helper()
	if _, err := client.MixerTrackInfo(0, timeout); !errors.Is(err, daw.ErrInvalidTrack) {
		t.Fatalf("track 0: expected ErrInvalidTrack, got %v", err)
	}
	if err := client.SetTrackStereoSep(1, 1.5); !errors.Is(err, daw.ErrValueOutOfRange) {
		t.Fatalf("stereo sep 1.5: expected ErrValueOutOfRange, got %v", err)
	}
	if err := client.SetTrackColor(1, "bad"); !errors.Is(err, daw.ErrValueOutOfRange) {
		t.Fatalf("invalid color: expected ErrValueOutOfRange, got %v", err)
	}
	gain := 0.5
	if err := client.SetMixerEQ(1, 4, &gain, nil, nil); !errors.Is(err, daw.ErrInvalidEQBand) {
		t.Fatalf("eq band 4: expected ErrInvalidEQBand, got %v", err)
	}
}
