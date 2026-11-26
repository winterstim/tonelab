package daw_test

import (
	"testing"
	"time"

	"github.com/winterstim/tonelab/internal/daw"
)

func (f *fakeFL) handlePluginControl(op string, r map[string]any) map[string]any {
	index := int(r["index"].(float64))
	slot := int(r["slot"].(float64))
	_, hasPlugin := f.pluginAt(index, slot)
	if !hasPlugin && (slot >= 0 || index < 0 || index >= len(f.channels)) {
		return map[string]any{"error": "no such plugin"}
	}
	switch op {
	case "plugpresets":
		return map[string]any{"count": 12}
	case "plugpreset_step":
		return map[string]any{"ok": true}
	case "plugwindow":
		vis, _ := r["visible"].(bool)
		if slot >= 0 && !vis {
			return map[string]any{"error": "cannot hide mixer FX plugin window"}
		}
		return map[string]any{"ok": true}
	}
	return map[string]any{"error": "unknown plugin op"}
}

func TestFLStudioPluginControl(t *testing.T) {
	fl, _ := newFL(t)
	count, err := fl.PluginPresetCount(daw.PluginTarget{Track: 1, FX: 2}, time.Second)
	if err != nil || count != 12 {
		t.Fatalf("unexpected preset count: %d, err=%v", count, err)
	}
	if err := fl.StepPluginPreset(daw.PluginTarget{Channel: 1}, 1); err != nil {
		t.Fatal(err)
	}
	if err := fl.SetPluginWindow(daw.PluginTarget{Channel: 1}, false); err != nil {
		t.Fatal(err)
	}
	if err := fl.SetPluginWindow(daw.PluginTarget{Track: 1, FX: 2}, false); err == nil {
		t.Fatal("expected error hiding mixer FX window")
	}
}
