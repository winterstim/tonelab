package daw

import (
	"errors"
	"time"
)

var (
	// ErrInvalidChannel indicates a channel index below 1 was provided.
	ErrInvalidChannel = errors.New("channel number starts at 1")
	// ErrInvalidStep indicates a step sequencer position below 1 was provided.
	ErrInvalidStep = errors.New("step number starts at 1")
)

// Channel describes one instrument, sampler, or clip slot in the channel rack.
type Channel struct {
	Number      int     `json:"channel_id"`
	Name        string  `json:"name"`
	Type        int     `json:"type"`
	TypeName    string  `json:"type_name"`
	TargetTrack int     `json:"target_track"`
	Color       string  `json:"color"`
	Volume      float64 `json:"volume"`
	VolumeDB    float64 `json:"volume_db"`
	Pan         float64 `json:"pan"`
	Pitch       float64 `json:"pitch"`
	PitchCents  int     `json:"pitch_cents"`
	Muted       bool    `json:"muted"`
	Soloed      bool    `json:"soloed"`
	Selected    bool    `json:"selected"`
}

// StepBit describes one 1-based step sequencer cell for a channel.
type StepBit struct {
	Step int  `json:"step"`
	On   bool `json:"on"`
}

// StepGrid holds the step sequencer state read from a channel.
type StepGrid struct {
	Channel int       `json:"channel_id"`
	Pattern int       `json:"pattern_id"`
	Steps   []StepBit `json:"steps"`
}

// ChannelClient exposes channel rack inspection and editing beyond the mixer.
type ChannelClient interface {
	// Channels lists all channels visible in the current channel group.
	Channels(timeout time.Duration) ([]Channel, error)
	// Channel returns the current state of one 1-based channel.
	Channel(channel int, timeout time.Duration) (Channel, error)
	// SetChannelName renames one 1-based channel.
	SetChannelName(channel int, name string) error
	// SetChannelColor sets the color (#RRGGBB) of one 1-based channel.
	SetChannelColor(channel int, colorHex string) error
	// SetChannelTargetTrack routes one channel to mixer track (0 = Master).
	SetChannelTargetTrack(channel, track int) error
	// SetChannelVolume sets normalized channel volume (0.0 to 1.0).
	SetChannelVolume(channel int, value float64) error
	// SetChannelVolumeDB sets channel volume to a level in dB as FL reports it.
	SetChannelVolumeDB(channel int, db float64) error
	// SetChannelPan sets normalized channel pan (0.0 left, 0.5 center, 1.0 right).
	SetChannelPan(channel int, value float64) error
	// SetChannelPitch sets channel pitch bend (-1..1) or cents offset (when cents is true).
	SetChannelPitch(channel int, value float64, cents bool) error
	// SetChannelMute sets channel mute state.
	SetChannelMute(channel int, muted bool) error
	// SetChannelSolo sets channel solo state.
	SetChannelSolo(channel int, soloed bool) error
	// SetChannelSelected selects or deselects a channel, optionally exclusively.
	SetChannelSelected(channel int, selected, exclusive bool) error
	// ChannelSteps reads steps (1..count) from the channel's step sequencer grid.
	ChannelSteps(channel, pattern, count int, timeout time.Duration) (StepGrid, error)
	// SetChannelSteps applies a batch of step sequencer grid updates in one call.
	SetChannelSteps(channel, pattern int, steps []StepBit) error
	// QuickQuantizeChannel triggers quick quantize on one channel (not undoable).
	QuickQuantizeChannel(channel int, startOnly bool) error
	// ShowChannelEditor shows, hides, or toggles the channel's plugin/settings window.
	ShowChannelEditor(channel int, visible *bool) error
}
