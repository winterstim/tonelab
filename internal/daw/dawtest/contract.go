// Package dawtest holds the behaviour every daw.Client must share, as one set
// of assertions run against both real backends and the fakes that stand in for
// them in other packages' tests.
//
// It exists because of a specific failure: a fake that accepted any parameter
// name made a recovery test pass while the recovery never happened, and a fake
// that answered instantly hid a network round-trip. A fake kinder than reality
// is worse than no test, and the only reliable guard is holding both to one
// contract rather than to one author's memory.
package dawtest

import (
	"errors"
	"testing"
	"time"

	"github.com/winterstim/tonelab/internal/daw"
)

// AssertClientContract is the whole shared contract. Every implementation of
// daw.Client, real or fake, is expected to pass it unchanged.
func AssertClientContract(t *testing.T, client daw.Client) {
	t.Helper()

	t.Run("describes its own parameters", func(t *testing.T) {
		assertParameterCatalog(t, client)
	})

	t.Run("rejects a parameter it does not have", func(t *testing.T) {
		err := client.SetParam(1, "definitely-not-a-parameter", 0.5)

		if !errors.Is(err, daw.ErrUnknownParam) {
			t.Fatalf("expected ErrUnknownParam so the agent can rename, got %v", err)
		}
	})

	t.Run("rejects a value of the wrong kind", func(t *testing.T) {
		params, err := daw.ParametersOf(client)
		if err != nil {
			t.Fatal(err)
		}

		for _, param := range params {
			wrong := any(true)
			if param.Kind == daw.Toggle {
				wrong = 0.5
			}

			if err := client.SetParam(1, param.Name, wrong); !errors.Is(err, daw.ErrParamKind) {
				t.Errorf("%s: expected ErrParamKind for a %T, got %v", param.Name, wrong, err)
			}
		}
	})

	t.Run("rejects a track index below one", func(t *testing.T) {
		err := client.SetParam(0, firstNumeric(t, client), 0.5)

		if !errors.Is(err, daw.ErrInvalidTrack) {
			t.Fatalf("expected ErrInvalidTrack, got %v", err)
		}
	})

	t.Run("rejects a value outside the normalized range", func(t *testing.T) {
		name := firstNumeric(t, client)

		for _, value := range []float64{-0.1, 1.5} {
			if err := client.SetParam(1, name, value); !errors.Is(err, daw.ErrValueOutOfRange) {
				t.Errorf("%v: expected ErrValueOutOfRange, got %v", value, err)
			}
		}
	})

	t.Run("rejects invalid send destinations and levels", func(t *testing.T) {
		if err := client.SetTrackSendVolume(1, 0, 0.5); !errors.Is(err, daw.ErrInvalidSend) {
			t.Errorf("destination: %v", err)
		}
		if err := client.SetTrackSendVolume(1, 2, 1.5); !errors.Is(err, daw.ErrValueOutOfRange) {
			t.Errorf("level: %v", err)
		}
	})

	t.Run("accepts what it says it accepts", func(t *testing.T) {
		params, err := daw.ParametersOf(client)
		if err != nil {
			t.Fatal(err)
		}
		for _, param := range params {
			value := any(0.5)
			if param.Kind == daw.Toggle {
				value = true
			}
			err := client.SetParam(1, param.Name, value)
			if err != nil && !errors.Is(err, daw.ErrParamKind) {
				t.Errorf("%s: reported as supported but rejected a valid value: %v", param.Name, err)
			}
		}
	})
	assertExtendedContracts(t, client)
}

func assertExtendedContracts(t *testing.T, client daw.Client) {
	t.Helper()
	if chClient, ok := client.(daw.ChannelClient); ok {
		t.Run("channels", func(t *testing.T) {
			AssertChannelContract(t, chClient)
		})
	}
	if patClient, ok := client.(daw.PatternClient); ok {
		t.Run("patterns", func(t *testing.T) {
			AssertPatternContract(t, patClient)
		})
	}
	if plClient, ok := client.(daw.PlaylistClient); ok {
		t.Run("playlist", func(t *testing.T) {
			AssertPlaylistContract(t, plClient)
		})
	}
	AssertMarkerAndPositionContract(t, client)
	if me, ok := client.(daw.MixerExtraClient); ok {
		t.Run("mixer_extra", func(t *testing.T) {
			AssertMixerExtraContract(t, me)
		})
	}
	if pc, ok := client.(daw.PluginControlClient); ok {
		t.Run("plugins_control", func(t *testing.T) {
			AssertPluginControlContract(t, pc)
		})
	}
	if wc, ok := client.(daw.WindowClient); ok {
		t.Run("windows", func(t *testing.T) {
			AssertWindowContract(t, wc)
		})
	}
}

func assertParameterCatalog(t *testing.T, client daw.Client) {
	t.Helper()
	params, err := daw.ParametersOf(client)
	if err != nil {
		t.Fatalf("a client must be able to describe itself: %v", err)
	}
	if len(params) == 0 {
		t.Fatal("a client reporting no parameters cannot be driven at all")
	}

	seen := map[string]bool{}
	for _, param := range params {
		if param.Name == "" {
			t.Error("a parameter without a name cannot be resolved")
		}
		if seen[param.Name] {
			t.Errorf("%q is reported twice, so resolution is ambiguous", param.Name)
		}
		seen[param.Name] = true
	}
}

func firstNumeric(t *testing.T, client daw.Client) string {
	t.Helper()

	params, err := daw.ParametersOf(client)
	if err != nil {
		t.Fatalf("client cannot describe itself: %v", err)
	}
	for _, param := range params {
		if param.Kind == daw.Numeric {
			return param.Name
		}
	}
	t.Fatal("no numeric parameter to test the range with")
	return ""
}

// AssertStateContract exercises stateful operations against a session with at
// least two tracks and a named parameter on the first track.
func AssertStateContract(t *testing.T, client daw.Client) {
	t.Helper()
	state := client.(interface {
		Tracks(time.Duration) ([]daw.Track, error)
		ReadParam(int, string, time.Duration) (any, error)
		Undo() error
		FXChain(int, time.Duration) ([]daw.FX, error)
		SetFXParam(int, int, int, float64) error
		ReadFXParam(int, int, int, time.Duration) (float64, error)
	})
	const timeout = 3 * time.Second
	tracks, err := state.Tracks(timeout)
	if err != nil || len(tracks) < 3 {
		t.Fatalf("tracks: %v, %v", tracks, err)
	}
	chain, err := state.FXChain(tracks[1].Number, timeout)
	if err != nil || len(chain) == 0 || len(chain[0].Params) == 0 {
		t.Fatalf("chain: %v, %v", chain, err)
	}
	fx, param := chain[0], chain[0].Params[0]
	if fx.Name == "" || param.Name == "" {
		t.Fatal("effect and parameter must have names")
	}
	track := tracks[1].Number
	original, err := state.ReadParam(track, "volume", timeout)
	if err != nil {
		t.Fatal(err)
	}
	initial, err := state.ReadFXParam(track, fx.Number, param.Number, timeout)
	if err != nil {
		t.Fatal(err)
	}
	changed := 0.21
	if initial == changed {
		changed = 0.79
	}
	if err = client.SetTrackVolume(track, .37); err != nil {
		t.Fatal(err)
	}
	if err = state.SetFXParam(track, fx.Number, param.Number, changed); err != nil {
		t.Fatal(err)
	}
	got, err := state.ReadFXParam(track, fx.Number, param.Number, timeout)
	if err != nil || got != changed {
		t.Fatalf("named effect %s/%s: %v, %v", fx.Name, param.Name, got, err)
	}
	if err = state.Undo(); err != nil {
		t.Fatal(err)
	}
	got, err = state.ReadFXParam(track, fx.Number, param.Number, timeout)
	if err != nil || got != initial {
		t.Fatalf("first undo: %v, %v", got, err)
	}
	volume, err := state.ReadParam(track, "volume", timeout)
	if err != nil || volume != float64(.37) {
		t.Fatalf("volume after first undo: %v, %v", volume, err)
	}
	if err = state.Undo(); err != nil {
		t.Fatal(err)
	}
	volume, err = state.ReadParam(track, "volume", timeout)
	if err != nil || volume != original {
		t.Fatalf("second undo: %v, %v", volume, err)
	}
	if err = client.SetTrackSendVolume(track, tracks[1].Number, .4); err != nil {
		t.Fatalf("send: %v", err)
	}
}
