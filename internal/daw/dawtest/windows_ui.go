package dawtest

import (
	"fmt"
	"time"

	"github.com/winterstim/tonelab/internal/daw"
)

var _ daw.WindowClient = (*Fake)(nil)

var defaultWindowOrder = []string{"mixer", "channel_rack", "playlist", "piano_roll", "browser"}

func (f *Fake) initWindows() {
	if f.windows != nil {
		return
	}
	f.windows = map[string]*daw.WindowInfo{
		"mixer":        {Name: "mixer", Visible: true, Focused: true},
		"channel_rack": {Name: "channel_rack", Visible: true},
		"playlist":     {Name: "playlist", Visible: true},
		"piano_roll":   {Name: "piano_roll"},
		"browser":      {Name: "browser", Visible: true},
	}
}

func validateWindow(window string) error {
	for _, name := range defaultWindowOrder {
		if window == name {
			return nil
		}
	}
	return fmt.Errorf("%w: got %q", daw.ErrInvalidWindow, window)
}

// Windows returns visibility and focus state for simulated FL Studio windows.
func (f *Fake) Windows(timeout time.Duration) ([]daw.WindowInfo, error) {
	if err := f.delay(timeout); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.initWindows()
	out := make([]daw.WindowInfo, 0, len(defaultWindowOrder))
	for _, name := range defaultWindowOrder {
		out = append(out, *f.windows[name])
	}
	return out, nil
}

// ShowWindow shows one named window (not undoable).
func (f *Fake) ShowWindow(window string) error {
	if err := validateWindow(window); err != nil {
		return err
	}
	f.reply()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.initWindows()
	f.windows[window].Visible = true
	return nil
}

// HideWindow hides one named window (not undoable).
func (f *Fake) HideWindow(window string) error {
	if err := validateWindow(window); err != nil {
		return err
	}
	f.reply()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.initWindows()
	f.windows[window].Visible = false
	f.windows[window].Focused = false
	return nil
}

// FocusWindow focuses one named window (not undoable).
func (f *Fake) FocusWindow(window string) error {
	if err := validateWindow(window); err != nil {
		return err
	}
	f.reply()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.initWindows()
	for name, info := range f.windows {
		info.Focused = name == window
		if name == window {
			info.Visible = true
		}
	}
	return nil
}

// SetHintMsg updates the simulated FL Studio hint message (not undoable).
func (f *Fake) SetHintMsg(message string) error {
	f.reply()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hintMsg = message
	return nil
}
