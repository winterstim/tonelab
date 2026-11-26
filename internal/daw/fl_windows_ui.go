package daw

import (
	"fmt"
	"time"
)

var _ WindowClient = (*FLStudio)(nil)

var validWindowNames = map[string]bool{
	"mixer":        true,
	"channel_rack": true,
	"playlist":     true,
	"piano_roll":   true,
	"browser":      true,
}

func validateWindowName(window string) error {
	if !validWindowNames[window] {
		return fmt.Errorf("%w: got %q", ErrInvalidWindow, window)
	}
	return nil
}

// Windows queries visibility and focus for FL Studio's five primary windows.
func (f *FLStudio) Windows(timeout time.Duration) ([]WindowInfo, error) {
	reply, err := f.ask(timeout, map[string]any{"op": "uistate"})
	if err != nil {
		return nil, err
	}
	rawList, _ := reply["windows"].([]any)
	out := make([]WindowInfo, 0, len(rawList))
	for _, raw := range rawList {
		entry, _ := raw.(map[string]any)
		name, _ := entry["name"].(string)
		vis, _ := entry["visible"].(bool)
		foc, _ := entry["focused"].(bool)
		out = append(out, WindowInfo{Name: name, Visible: vis, Focused: foc})
	}
	return out, nil
}

// ShowWindow opens one primary FL Studio window.
func (f *FLStudio) ShowWindow(window string) error {
	return f.windowAction(window, "show")
}

// HideWindow hides one primary FL Studio window.
func (f *FLStudio) HideWindow(window string) error {
	return f.windowAction(window, "hide")
}

// FocusWindow focuses one primary FL Studio window.
func (f *FLStudio) FocusWindow(window string) error {
	return f.windowAction(window, "focus")
}

func (f *FLStudio) windowAction(window, action string) error {
	if err := validateWindowName(window); err != nil {
		return err
	}
	_, err := f.ask(flReplyTimeout, map[string]any{"op": "uiwin", "window": window, "action": action})
	return err
}

// SetHintMsg displays a message in FL Studio's hint panel.
func (f *FLStudio) SetHintMsg(message string) error {
	_, err := f.ask(flReplyTimeout, map[string]any{"op": "uihint", "message": message})
	return err
}
