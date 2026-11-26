package daw

import (
	"fmt"
	"math"
	"time"
)

// TransportExtraClient exposes recording, tempo, metronome, and precount controls.
type TransportExtraClient interface {
	// SetRecording sets transport recording arm state.
	SetRecording(enabled bool) error
	// SetTempo sets project tempo in BPM (10.0 to 522.0).
	SetTempo(bpm float64) error
	// SetMetronome enables or disables the metronome click.
	SetMetronome(enabled bool) error
	// SetPrecount enables or disables recording countdown precount.
	SetPrecount(enabled bool) error
}

var _ TransportExtraClient = (*FLStudio)(nil)

// SetRecording sets FL Studio transport recording state idempotently.
func (f *FLStudio) SetRecording(enabled bool) error {
	_, err := f.ask(flReplyTimeout, map[string]any{"op": "trset_rec", "enabled": enabled})
	return err
}

// SetTempo sets FL Studio project tempo in BPM (10.0 to 522.0).
func (f *FLStudio) SetTempo(bpm float64) error {
	if math.IsNaN(bpm) || math.IsInf(bpm, 0) || bpm < 10 || bpm > 522 {
		return fmt.Errorf("%w: tempo must be between 10 and 522 BPM", ErrValueOutOfRange)
	}
	_, err := f.ask(flReplyTimeout, map[string]any{"op": "trset_tempo", "bpm": bpm})
	return err
}

// SetMetronome sets FL Studio metronome click state idempotently.
func (f *FLStudio) SetMetronome(enabled bool) error {
	_, err := f.ask(flReplyTimeout, map[string]any{"op": "trset_metro", "enabled": enabled})
	return err
}

// SetPrecount sets FL Studio precount countdown state idempotently.
func (f *FLStudio) SetPrecount(enabled bool) error {
	_, err := f.ask(flReplyTimeout, map[string]any{"op": "trset_precount", "enabled": enabled})
	return err
}

// TempoState reads the current TransportState with explicit timeout.
func (f *FLStudio) TempoState(timeout time.Duration) (TransportState, error) {
	return f.TransportState(timeout)
}
