package daw

import (
	"errors"
	"math"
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

// ErrMarkerExists means a marker already sits at the requested tick. FL
// toggles markers by position, so adding there would delete the old one.
var ErrMarkerExists = errors.New("a marker already exists at that position")

// Marker represents one arrangement time marker reported by FL Studio.
type Marker struct {
	Index int    `json:"index"`
	Name  string `json:"name"`
}

// MarkerClient exposes arrangement markers in FL Studio.
type MarkerClient interface {
	// Markers lists arrangement markers starting from index 0.
	Markers(timeout time.Duration) ([]Marker, error)
	// AddMarker inserts a time marker at ticks (or the current time if nil).
	// It fails with ErrMarkerExists when a marker already sits there.
	AddMarker(name string, ticks *int) error
	// JumpToMarker jumps relative to the current arrangement position (e.g. -1 or +1).
	JumpToMarker(delta int, selectMarker bool) error
	// RemoveMarkerAt deletes the marker at an absolute tick.
	RemoveMarkerAt(ticks int) error
}

// TransportPositionClient exposes song position, loop mode, and playback speed.
type TransportPositionClient interface {
	// SetSongPosition moves the normalized playback position (0.0 to 1.0).
	SetSongPosition(position float64) error
	// SetSongPositionTicks moves playback to an absolute tick, which works
	// even when the song is empty and fractional positions collapse to 0.
	SetSongPositionTicks(ticks int) error
	// SetLoopMode switches between "pattern" and "song" loop modes.
	SetLoopMode(mode string) error
	// SetPlaybackSpeed sets playback speed multiplier (0.25 to 4.0). Not readable or undoable in FL.
	SetPlaybackSpeed(multiplier float64) error
}

// BeatsPerBar is the bar length used for bar numbers (4/4, FL's default).
const BeatsPerBar = 4

// BarFromTicks converts an absolute tick to a 1-based bar number.
func BarFromTicks(ticks, ppq int) float64 {
	if ppq <= 0 {
		return 0
	}
	return float64(ticks)/float64(ppq*BeatsPerBar) + 1
}

// TicksFromBar converts a 1-based bar number to an absolute tick.
func TicksFromBar(bar float64, ppq int) int {
	return int(math.Round((bar - 1) * float64(ppq*BeatsPerBar)))
}
