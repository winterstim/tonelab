package daw

import (
	"errors"
	"time"
)

const (
	// LoopPattern selects FL Studio's pattern loop mode.
	LoopPattern = "pattern"
	// LoopSong selects FL Studio's song/playlist loop mode.
	LoopSong = "song"
)

// ErrInvalidMarkerDelta indicates a zero marker jump delta was requested.
var ErrInvalidMarkerDelta = errors.New("marker jump delta must be non-zero")

// Marker represents one arrangement time marker reported by FL Studio.
type Marker struct {
	Index int    `json:"index"`
	Name  string `json:"name"`
}

// MarkerClient exposes arrangement markers in FL Studio.
type MarkerClient interface {
	// Markers lists arrangement markers starting from index 0.
	Markers(timeout time.Duration) ([]Marker, error)
	// AddMarker inserts an automatic time marker at ticks (or current time if nil). Not undoable.
	AddMarker(name string, ticks *int) error
	// JumpToMarker jumps relative to the current arrangement position (e.g. -1 or +1).
	JumpToMarker(delta int, selectMarker bool) error
}

// TransportPositionClient exposes song position, loop mode, and playback speed.
type TransportPositionClient interface {
	// SetSongPosition moves the normalized playback position (0.0 to 1.0).
	SetSongPosition(position float64) error
	// SetLoopMode switches between "pattern" and "song" loop modes.
	SetLoopMode(mode string) error
	// SetPlaybackSpeed sets playback speed multiplier (0.25 to 4.0). Not readable or undoable in FL.
	SetPlaybackSpeed(multiplier float64) error
}
