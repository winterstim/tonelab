package daw

import (
	"fmt"
	"math"
	"strings"
	"time"
)

var (
	_ MarkerClient            = (*FLStudio)(nil)
	_ TransportPositionClient = (*FLStudio)(nil)
)

// Markers returns all non-empty arrangement markers from FL Studio.
func (f *FLStudio) Markers(timeout time.Duration) ([]Marker, error) {
	reply, err := f.ask(timeout, map[string]any{"op": "markers"})
	if err != nil {
		return nil, err
	}
	rawList, _ := reply["markers"].([]any)
	out := make([]Marker, 0, len(rawList))
	for _, item := range rawList {
		entry, _ := item.(map[string]any)
		idx, _ := numeric(entry["index"])
		name, _ := entry["name"].(string)
		out = append(out, Marker{Index: int(idx), Name: name})
	}
	return out, nil
}

// AddMarker creates an automatic arrangement time marker (not undoable).
func (f *FLStudio) AddMarker(name string, ticks *int) error {
	req := map[string]any{"op": "marker_add", "name": name}
	if ticks != nil {
		if *ticks < 0 {
			return fmt.Errorf("%w: ticks must be >= 0", ErrValueOutOfRange)
		}
		req["ticks"] = *ticks
	}
	_, err := f.ask(flReplyTimeout, req)
	if err != nil && strings.Contains(err.Error(), "marker exists") {
		return fmt.Errorf("%w: %w", ErrMarkerExists, err)
	}
	return err
}

// RemoveMarkerAt deletes the marker at an absolute tick.
func (f *FLStudio) RemoveMarkerAt(ticks int) error {
	if ticks < 0 {
		return fmt.Errorf("%w: ticks must be >= 0", ErrValueOutOfRange)
	}
	_, err := f.ask(flReplyTimeout, map[string]any{"op": "marker_remove", "ticks": ticks})
	return err
}

// JumpToMarker jumps by relative marker delta (such as -1 or +1).
func (f *FLStudio) JumpToMarker(delta int, selectMarker bool) error {
	if delta == 0 {
		return ErrInvalidMarkerDelta
	}
	_, err := f.ask(flReplyTimeout, map[string]any{"op": "marker_jump", "delta": delta, "select": selectMarker})
	return err
}

// SetSongPositionTicks moves playback to an absolute tick.
func (f *FLStudio) SetSongPositionTicks(ticks int) error {
	if ticks < 0 {
		return fmt.Errorf("%w: ticks must be >= 0", ErrValueOutOfRange)
	}
	_, err := f.ask(flReplyTimeout, map[string]any{"op": "trset_pos", "ticks": ticks})
	return err
}

// SetSongPosition moves the normalized playback position (0.0 to 1.0).
func (f *FLStudio) SetSongPosition(position float64) error {
	if err := validateNormalized(position); err != nil {
		return err
	}
	_, err := f.ask(flReplyTimeout, map[string]any{"op": "trset_pos", "position": position})
	return err
}

// SetLoopMode sets FL Studio's pattern or song loop mode.
func (f *FLStudio) SetLoopMode(mode string) error {
	if mode != LoopPattern && mode != LoopSong {
		return fmt.Errorf("%w: loop mode must be %q or %q", ErrValueOutOfRange, LoopPattern, LoopSong)
	}
	_, err := f.ask(flReplyTimeout, map[string]any{"op": "trset_loop", "mode": mode})
	return err
}

// SetPlaybackSpeed sets playback speed multiplier (0.25 to 4.0).
func (f *FLStudio) SetPlaybackSpeed(multiplier float64) error {
	if math.IsNaN(multiplier) || math.IsInf(multiplier, 0) || multiplier < 0.25 || multiplier > 4.0 {
		return fmt.Errorf("%w: playback speed must be between 0.25 and 4.0", ErrValueOutOfRange)
	}
	_, err := f.ask(flReplyTimeout, map[string]any{"op": "trset_speed", "speed": multiplier})
	return err
}
