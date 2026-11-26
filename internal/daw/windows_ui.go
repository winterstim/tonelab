package daw

import (
	"errors"
	"time"
)

// ErrInvalidWindow indicates an unknown FL Studio window name was supplied.
var ErrInvalidWindow = errors.New("window must be mixer, channel_rack, playlist, piano_roll, or browser")

// WindowInfo describes visibility and focus for one primary FL Studio window.
type WindowInfo struct {
	Name    string `json:"name"`
	Visible bool   `json:"visible"`
	Focused bool   `json:"focused"`
}

// WindowClient exposes FL Studio window visibility, focus, and hint bar messages.
type WindowClient interface {
	// Windows returns visibility and focus for primary FL Studio windows.
	Windows(timeout time.Duration) ([]WindowInfo, error)
	// ShowWindow opens a named FL Studio window (not undoable).
	ShowWindow(window string) error
	// HideWindow hides a named FL Studio window (not undoable).
	HideWindow(window string) error
	// FocusWindow focuses a named FL Studio window (not undoable).
	FocusWindow(window string) error
	// SetHintMsg sets FL Studio's hint bar text (not undoable).
	SetHintMsg(message string) error
}
