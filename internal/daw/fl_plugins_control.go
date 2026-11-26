package daw

import (
	"fmt"
	"time"
)

var _ PluginControlClient = (*FLStudio)(nil)

func (f *FLStudio) resolveFLPluginSlot(target PluginTarget) (flSlot, error) {
	if target.Channel > 0 {
		return flSlot{index: target.Channel - 1, slot: -1}, nil
	}
	if target.Track < 1 {
		return flSlot{}, fmt.Errorf("%w, got %d", ErrInvalidTrack, target.Track)
	}
	if target.FX < 1 {
		return flSlot{}, fmt.Errorf("%w: fx_id starts at 1", ErrValueUnknown)
	}
	at, err := f.slotOf(target.Track, target.FX)
	if err == nil {
		return at, nil
	}
	if _, chainErr := f.FXChain(target.Track, flReplyTimeout); chainErr != nil {
		return flSlot{}, chainErr
	}
	return f.slotOf(target.Track, target.FX)
}

// PluginPresetCount returns the number of presets reported by FL Studio.
func (f *FLStudio) PluginPresetCount(target PluginTarget, timeout time.Duration) (int, error) {
	at, err := f.resolveFLPluginSlot(target)
	if err != nil {
		return 0, err
	}
	reply, err := f.ask(timeout, map[string]any{"op": "plugpresets", "index": at.index, "slot": at.slot})
	if err != nil {
		return 0, err
	}
	count, _ := numeric(reply["count"])
	return int(count), nil
}

// StepPluginPreset moves to the next (delta > 0) or previous (delta < 0) preset.
func (f *FLStudio) StepPluginPreset(target PluginTarget, delta int) error {
	if delta != 1 && delta != -1 {
		return fmt.Errorf("%w: preset step delta must be 1 or -1", ErrValueOutOfRange)
	}
	at, err := f.resolveFLPluginSlot(target)
	if err != nil {
		return err
	}
	_, err = f.ask(flReplyTimeout, map[string]any{"op": "plugpreset_step", "index": at.index, "slot": at.slot, "delta": delta})
	return err
}

// SetPluginWindow opens or hides a plugin editor window.
func (f *FLStudio) SetPluginWindow(target PluginTarget, visible bool) error {
	at, err := f.resolveFLPluginSlot(target)
	if err != nil {
		return err
	}
	if at.slot >= 0 && !visible {
		return fmt.Errorf("%w: mixer FX windows can only be shown/focused with mixer.focusEditor", ErrUnsupportedPluginWindow)
	}
	_, err = f.ask(flReplyTimeout, map[string]any{"op": "plugwindow", "index": at.index, "slot": at.slot, "visible": visible})
	return err
}
