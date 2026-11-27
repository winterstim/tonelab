// Package daw provides a DAW-neutral interface for normalized controls.
package daw

import (
	"encoding/json"
	"errors"
	"math"
)

// Separate sentinels because the agent recovers from each differently, and
// the tools layer maps them onto structured codes.
var (
	ErrInvalidTrack    = errors.New("daw: track index must be 1 or greater")
	ErrInvalidSend     = errors.New("daw: send index must be 1 or greater")
	ErrValueOutOfRange = errors.New("daw: value must be between 0.0 and 1.0")
)

// Client is the seam a second DAW implements. Track-level parameters only,
// which is the whole of MVP scope.
type Client interface {
	Play() error
	Stop() error

	// SetParam dispatches inside the backend because a name maps to a
	// command differently per DAW. Layers above resolve names, never
	// translate them.
	SetParam(track int, name string, value any) error

	SetTrackVolume(track int, value float64) error
	SetTrackPan(track int, value float64) error
	SetTrackMute(track int, muted bool) error
	SetTrackSolo(track int, soloed bool) error
	SetTrackSendVolume(track, send int, value float64) error
}

// Sender is narrowed to the one method used, so this layer neither depends on
// the OSC package's concrete type nor needs a socket to test.
type Sender interface {
	Send(address string, args ...any) error
}

// UndoGrouper is an optional capability for backends that can collapse a
// sequence of writes into a single undo entry.
type UndoGrouper interface {
	BeginUndoGroup(label string)
	EndUndoGroup()
}

// Track is a track as the DAW describes it, which is what lets a user say
// "the vocals" instead of a number they would have to look up.
type Track struct {
	Number int    `json:"number"`
	Name   string `json:"name"`
}

// FX is one effect on a track as the DAW names it, with the parameters it
// reports. Nothing here is known ahead of time: a plugin Tonelab has never
// seen arrives the same way as one it has.
type FX struct {
	Number int       `json:"number"`
	Name   string    `json:"name"`
	Params []FXParam `json:"params"`
}

// FXParam identifies a named control within one plugin slot.
type FXParam struct {
	Number int    `json:"number"`
	Name   string `json:"name"`
	// Kind is "" for a continuous control, "switch" for two states, "list"
	// for a known number of states (in Steps), "discrete" for stepped
	// with the count unknown. A model sending 0.8 to a switch gets
	// something it did not ask for, so it is told which is which.
	Kind  string `json:"kind,omitempty"`
	Steps int    `json:"steps,omitempty"`
}

// SendState describes both the route switch and its normalized level.
type SendState struct {
	Routed bool    `json:"routed"`
	Value  float64 `json:"value"`
}

// VersionInfo describes the responding DAW and its version.
type VersionInfo struct {
	FLVersion    string `json:"fl_version,omitempty"`
	ScriptingAPI int    `json:"scripting_api,omitempty"`
}

// TransportState reports playback, position, loop mode, recording, tempo, and click state.
type TransportState struct {
	Playing   bool    `json:"playing"`
	Position  float64 `json:"position"`
	LoopMode  string  `json:"loop_mode,omitempty"`
	Recording bool    `json:"recording"`
	TempoBPM  float64 `json:"tempo_bpm,omitempty"`
	Metronome bool    `json:"metronome"`
	Precount  bool    `json:"precount"`
	// PositionTicks is the absolute song position; PPQ is ticks per quarter note.
	PositionTicks int     `json:"position_ticks"`
	PPQ           int     `json:"ppq,omitempty"`
	Bar           float64 `json:"bar,omitempty"`
}

// MarshalJSON adds the level in decibels, worked out from the fader curve
// since FL reports sends only as a normalized level. It is labelled an
// estimate so a reader does not take it for a value FL measured.
func (s SendState) MarshalJSON() ([]byte, error) {
	out := map[string]any{"routed": s.Routed, "value": s.Value}
	if s.Routed && s.Value > 0 {
		out["db_estimate"] = math.Round(VolumeDB(s.Value)*100) / 100
	}
	return json.Marshal(out)
}
