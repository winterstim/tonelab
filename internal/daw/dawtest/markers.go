package dawtest

import (
	"fmt"
	"math"
	"time"

	"github.com/winterstim/tonelab/internal/daw"
)

var (
	_ daw.MarkerClient            = (*Fake)(nil)
	_ daw.TransportPositionClient = (*Fake)(nil)
	_ daw.TransportExtraClient    = (*Fake)(nil)
)

// Markers returns simulated arrangement markers starting at index 0.
func (f *Fake) Markers(timeout time.Duration) ([]daw.Marker, error) {
	if err := f.delay(timeout); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]daw.Marker, 0, len(f.session.Markers))
	for i, name := range f.session.Markers {
		if name == "" {
			break
		}
		out = append(out, daw.Marker{Index: i, Name: name})
	}
	return out, nil
}

// AddMarker appends a marker; like FL, only one marker fits on a tick.
func (f *Fake) AddMarker(name string, ticks *int) error {
	if ticks != nil && *ticks < 0 {
		return fmt.Errorf("%w: ticks must be >= 0", daw.ErrValueOutOfRange)
	}
	f.reply()
	f.mu.Lock()
	defer f.mu.Unlock()
	at := f.session.PositionTicks
	if ticks != nil {
		at = *ticks
	}
	if f.markerTicks == nil {
		f.markerTicks = map[int]string{}
	}
	if _, taken := f.markerTicks[at]; taken {
		return daw.ErrMarkerExists
	}
	f.markerTicks[at] = name
	f.session.Markers = append(f.session.Markers, name)
	return nil
}

// RemoveMarkerAt deletes the marker at an absolute tick.
func (f *Fake) RemoveMarkerAt(ticks int) error {
	f.reply()
	f.mu.Lock()
	defer f.mu.Unlock()
	name, ok := f.markerTicks[ticks]
	if !ok {
		return fmt.Errorf("%w: no marker at tick %d", daw.ErrValueOutOfRange, ticks)
	}
	delete(f.markerTicks, ticks)
	for i, m := range f.session.Markers {
		if m == name {
			f.session.Markers = append(f.session.Markers[:i], f.session.Markers[i+1:]...)
			break
		}
	}
	return nil
}

// JumpToMarker moves playback position relative to marker sequence.
func (f *Fake) JumpToMarker(delta int, _ bool) error {
	if delta == 0 {
		return daw.ErrInvalidMarkerDelta
	}
	f.reply()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.snapshot()
	n := max(1, len(f.session.Markers))
	idx := max(0, min(n-1, f.markerCursor+delta))
	f.markerCursor = idx
	f.session.Position = float64(idx) / float64(max(1, n))
	return nil
}

// fakePPQ matches FL's default ticks per quarter note.
const fakePPQ = 96

// SetSongPositionTicks moves playback to an absolute tick.
func (f *Fake) SetSongPositionTicks(ticks int) error {
	if ticks < 0 {
		return fmt.Errorf("%w: ticks must be >= 0", daw.ErrValueOutOfRange)
	}
	f.reply()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.snapshot()
	f.session.PositionTicks = ticks
	return nil
}

// SetSongPosition moves the normalized playback position (0..1).
func (f *Fake) SetSongPosition(position float64) error {
	if err := valid(position); err != nil {
		return err
	}
	f.reply()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.snapshot()
	f.session.Position = position
	return nil
}

// SetLoopMode sets "pattern" or "song" loop mode.
func (f *Fake) SetLoopMode(mode string) error {
	if mode != daw.LoopPattern && mode != daw.LoopSong {
		return fmt.Errorf("%w: loop mode must be %q or %q", daw.ErrValueOutOfRange, daw.LoopPattern, daw.LoopSong)
	}
	f.reply()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.snapshot()
	f.session.LoopMode = mode
	return nil
}

// SetPlaybackSpeed sets playback speed multiplier (0.25 to 4.0). Not readable or undoable in FL.
func (f *Fake) SetPlaybackSpeed(multiplier float64) error {
	if math.IsNaN(multiplier) || math.IsInf(multiplier, 0) || multiplier < 0.25 || multiplier > 4.0 {
		return fmt.Errorf("%w: playback speed must be between 0.25 and 4.0", daw.ErrValueOutOfRange)
	}
	f.reply()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.playbackSpeed = multiplier
	return nil
}

// SetRecording sets transport recording arm state.
func (f *Fake) SetRecording(enabled bool) error {
	f.reply()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.snapshot()
	f.session.Recording = enabled
	return nil
}

// SetTempo sets project tempo in BPM (10 to 522).
func (f *Fake) SetTempo(bpm float64) error {
	if math.IsNaN(bpm) || math.IsInf(bpm, 0) || bpm < 10 || bpm > 522 {
		return fmt.Errorf("%w: tempo must be between 10 and 522 BPM", daw.ErrValueOutOfRange)
	}
	f.reply()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.snapshot()
	f.session.TempoBPM = bpm
	return nil
}

// SetMetronome enables or disables the metronome click.
func (f *Fake) SetMetronome(enabled bool) error {
	f.reply()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.snapshot()
	f.session.Metronome = enabled
	return nil
}

// SetPrecount enables or disables recording countdown precount.
func (f *Fake) SetPrecount(enabled bool) error {
	f.reply()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.snapshot()
	f.session.Precount = enabled
	return nil
}
