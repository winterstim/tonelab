package dawtest

import (
	"fmt"
	"time"

	"github.com/winterstim/tonelab/internal/daw"
)

var _ daw.PluginControlClient = (*Fake)(nil)

func (f *Fake) validatePluginTarget(target daw.PluginTarget) error {
	if target.Channel > 0 {
		if target.Channel > len(f.session.Channels) {
			return daw.ErrValueUnknown
		}
		return nil
	}
	if target.Track < 1 {
		return daw.ErrInvalidTrack
	}
	if target.FX < 1 {
		return fmt.Errorf("%w: fx_id starts at 1", daw.ErrValueUnknown)
	}
	tr, err := f.track(target.Track)
	if err != nil {
		return err
	}
	if target.FX > len(tr.Plugins) {
		return daw.ErrValueUnknown
	}
	return nil
}

// PluginPresetCount returns simulated preset count for a plugin target.
func (f *Fake) PluginPresetCount(target daw.PluginTarget, timeout time.Duration) (int, error) {
	if err := f.delay(timeout); err != nil {
		return 0, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.validatePluginTarget(target); err != nil {
		return 0, err
	}
	return 8, nil
}

// StepPluginPreset steps presets for a valid plugin target (not undoable).
func (f *Fake) StepPluginPreset(target daw.PluginTarget, delta int) error {
	if delta != 1 && delta != -1 {
		return fmt.Errorf("%w: preset step delta must be 1 or -1", daw.ErrValueOutOfRange)
	}
	f.reply()
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.validatePluginTarget(target)
}

// SetPluginWindow opens or hides a plugin window (not undoable).
func (f *Fake) SetPluginWindow(target daw.PluginTarget, visible bool) error {
	f.reply()
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.validatePluginTarget(target); err != nil {
		return err
	}
	if target.Channel == 0 && !visible {
		return fmt.Errorf("%w: mixer FX windows can only be shown/focused", daw.ErrUnsupportedPluginWindow)
	}
	return nil
}
