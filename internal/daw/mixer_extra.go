package daw

import (
	"errors"
	"time"
)

// ErrInvalidEQBand indicates an EQ band outside 1..3 was specified.
var ErrInvalidEQBand = errors.New("EQ band must be between 1 and 3")

// MixerTrackInfo describes extended mixer track properties beyond level and pan.
type MixerTrackInfo struct {
	Number           int     `json:"track_id"`
	Name             string  `json:"name"`
	Color            string  `json:"color"`
	Armed            bool    `json:"armed"`
	StereoSep        float64 `json:"stereo_sep"`
	PolarityReversed bool    `json:"polarity_reversed"`
	SwapChannels     bool    `json:"swap_channels"`
	SlotsEnabled     bool    `json:"slots_enabled"`
}

// MixerEQBand describes one 1-based band of FL Studio's 3-band track EQ.
type MixerEQBand struct {
	Band        int     `json:"band"`
	Gain        float64 `json:"gain"`
	GainDB      float64 `json:"gain_db"`
	Frequency   float64 `json:"frequency"`
	FrequencyHz float64 `json:"frequency_hz"`
	Bandwidth   float64 `json:"bandwidth"`
}

// MixerExtraClient exposes track metadata, stereo/polarity controls, FX bypass,
// built-in 3-band EQ, and channel-to-mixer linking.
type MixerExtraClient interface {
	// MixerTrackInfo returns extended properties for one 1-based mixer track.
	MixerTrackInfo(track int, timeout time.Duration) (MixerTrackInfo, error)
	// SetTrackName renames one 1-based mixer track.
	SetTrackName(track int, name string) error
	// SetTrackColor sets one 1-based mixer track's #RRGGBB color.
	SetTrackColor(track int, colorHex string) error
	// SetTrackArmed sets track recording arm state.
	SetTrackArmed(track int, armed bool) error
	// SetTrackStereoSep sets stereo separation (-1.0 full merge to +1.0 max separation).
	SetTrackStereoSep(track int, sep float64) error
	// SetTrackPolarity sets track phase polarity inversion.
	SetTrackPolarity(track int, reversed bool) error
	// SetTrackSwapChannels swaps left and right stereo channels on a track.
	SetTrackSwapChannels(track int, swap bool) error
	// SetTrackSlotsEnabled enables or bypasses all FX slots on a track.
	SetTrackSlotsEnabled(track int, enabled bool) error
	// MixerEQ reads all 3 built-in EQ bands on one mixer track.
	MixerEQ(track int, timeout time.Duration) ([]MixerEQBand, error)
	// SetMixerEQ sets normalized gain, frequency, and/or bandwidth (0..1) on 1-based band 1..3.
	SetMixerEQ(track, band int, gain, freq, bandwidth *float64) error
	// SetMixerEQUnits sets band gain in dB and/or frequency in Hz as FL reports them.
	SetMixerEQUnits(track, band int, gainDB, freqHz *float64) error
	// LinkTrackToChannel links a 1-based channel to a 1-based mixer track.
	LinkTrackToChannel(track, channel int) error
}
