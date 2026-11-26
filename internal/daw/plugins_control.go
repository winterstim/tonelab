package daw

import (
	"errors"
	"time"
)

// ErrUnsupportedPluginWindow indicates the requested window operation is not
// supported for that plugin slot type (for instance, hiding a mixer FX window).
var ErrUnsupportedPluginWindow = errors.New("plugin window action not supported for mixer FX slots")

// PluginTarget addresses either a mixer effect slot (track_id + fx_id) or a
// channel rack generator instrument (channel_id).
type PluginTarget struct {
	Track   int `json:"track_id,omitempty"`
	FX      int `json:"fx_id,omitempty"`
	Channel int `json:"channel_id,omitempty"`
}

// PluginControlClient exposes preset stepping and plugin window controls.
type PluginControlClient interface {
	// PluginPresetCount returns the number of presets for a plugin target.
	PluginPresetCount(target PluginTarget, timeout time.Duration) (int, error)
	// StepPluginPreset steps to the next (delta > 0) or previous (delta < 0) preset (not undoable).
	StepPluginPreset(target PluginTarget, delta int) error
	// SetPluginWindow opens or closes a plugin editor window (not undoable).
	SetPluginWindow(target PluginTarget, visible bool) error
}
