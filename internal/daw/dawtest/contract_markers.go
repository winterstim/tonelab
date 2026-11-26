package dawtest

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/winterstim/tonelab/internal/daw"
)

// AssertMarkerAndPositionContract verifies MarkerClient and TransportPositionClient.
func AssertMarkerAndPositionContract(t *testing.T, client daw.Client) {
	t.Helper()
	if mc, ok := client.(daw.MarkerClient); ok {
		assertMarkerContract(t, mc)
	}
	if tc, ok := client.(daw.TransportPositionClient); ok {
		assertTransportPositionContract(t, client, tc)
	}
	if te, ok := client.(daw.TransportExtraClient); ok {
		assertTransportExtraContract(t, client, te)
	}
}

func assertTransportExtraContract(t *testing.T, client daw.Client, te daw.TransportExtraClient) {
	t.Helper()
	const timeout = 2 * time.Second
	if err := te.SetTempo(5); !errors.Is(err, daw.ErrValueOutOfRange) {
		t.Fatalf("tempo 5: expected ErrValueOutOfRange, got %v", err)
	}
	for _, fn := range []func() error{
		func() error { return te.SetRecording(true) },
		func() error { return te.SetTempo(128.5) },
		func() error { return te.SetMetronome(true) },
		func() error { return te.SetPrecount(true) },
	} {
		if err := fn(); err != nil {
			t.Fatal(err)
		}
	}
	if st, ok := client.(interface {
		TransportState(time.Duration) (daw.TransportState, error)
	}); ok {
		state, err := st.TransportState(timeout)
		if err != nil || !state.Recording || math.Abs(state.TempoBPM-128.5) > 1e-6 || !state.Metronome || !state.Precount {
			t.Fatalf("unexpected transport extras: %+v, err=%v", state, err)
		}
	}
}

func assertMarkerContract(t *testing.T, mc daw.MarkerClient) {
	t.Helper()
	const timeout = 2 * time.Second
	if err := mc.JumpToMarker(0, false); !errors.Is(err, daw.ErrInvalidMarkerDelta) {
		t.Fatalf("delta 0: expected ErrInvalidMarkerDelta, got %v", err)
	}
	if err := mc.AddMarker("Chorus", nil); err != nil {
		t.Fatal(err)
	}
	list, err := mc.Markers(timeout)
	if err != nil || len(list) == 0 {
		t.Fatalf("markers: %v, len=%d", err, len(list))
	}
	if err := mc.JumpToMarker(1, true); err != nil {
		t.Fatal(err)
	}
}

func assertTransportPositionContract(t *testing.T, client daw.Client, tc daw.TransportPositionClient) {
	t.Helper()
	const timeout = 2 * time.Second
	if err := tc.SetSongPosition(1.5); !errors.Is(err, daw.ErrValueOutOfRange) {
		t.Fatalf("pos 1.5: expected ErrValueOutOfRange, got %v", err)
	}
	if err := tc.SetLoopMode("invalid"); !errors.Is(err, daw.ErrValueOutOfRange) {
		t.Fatalf("loop invalid: expected ErrValueOutOfRange, got %v", err)
	}
	if err := tc.SetPlaybackSpeed(10); !errors.Is(err, daw.ErrValueOutOfRange) {
		t.Fatalf("speed 10: expected ErrValueOutOfRange, got %v", err)
	}
	if err := tc.SetSongPosition(0.45); err != nil {
		t.Fatal(err)
	}
	if err := tc.SetLoopMode(daw.LoopPattern); err != nil {
		t.Fatal(err)
	}
	if err := tc.SetPlaybackSpeed(1.5); err != nil {
		t.Fatal(err)
	}
	if st, ok := client.(interface {
		TransportState(time.Duration) (daw.TransportState, error)
	}); ok {
		state, err := st.TransportState(timeout)
		if err != nil || math.Abs(state.Position-0.45) > 1e-6 || state.LoopMode != daw.LoopPattern {
			t.Fatalf("unexpected transport state: %+v, err=%v", state, err)
		}
	}
}
