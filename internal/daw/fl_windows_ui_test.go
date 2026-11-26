package daw_test

import (
	"testing"
	"time"

	"github.com/winterstim/tonelab/internal/daw"
)

var fakeWindowOrder = []string{"mixer", "channel_rack", "playlist", "piano_roll", "browser"}

func (f *fakeFL) initFakeWindows() {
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

func (f *fakeFL) handleUI(op string, r map[string]any) map[string]any {
	f.initFakeWindows()
	switch op {
	case "uistate":
		out := make([]map[string]any, 0, len(fakeWindowOrder))
		for _, name := range fakeWindowOrder {
			w := f.windows[name]
			out = append(out, map[string]any{"name": w.Name, "visible": w.Visible, "focused": w.Focused})
		}
		return map[string]any{"windows": out}
	case "uihint":
		f.hintMsg, _ = r["message"].(string)
		return map[string]any{"ok": true}
	case "uiwin":
		win, _ := r["window"].(string)
		w, ok := f.windows[win]
		if !ok {
			return map[string]any{"error": "unknown window"}
		}
		switch r["action"] {
		case "show":
			w.Visible = true
		case "hide":
			w.Visible = false
			w.Focused = false
		case "focus":
			for name, info := range f.windows {
				info.Focused = name == win
				if name == win {
					info.Visible = true
				}
			}
		default:
			return map[string]any{"error": "unknown window action"}
		}
		return map[string]any{"ok": true}
	}
	return map[string]any{"error": "unknown ui op"}
}

func TestFLStudioWindowsAndHints(t *testing.T) {
	fl, fake := newFL(t)
	if err := fl.SetHintMsg("Rendered preview"); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	gotHint := fake.hintMsg
	fake.mu.Unlock()
	if gotHint != "Rendered preview" {
		t.Fatalf("unexpected hint: %q", gotHint)
	}
	if err := fl.FocusWindow("browser"); err != nil {
		t.Fatal(err)
	}
	list, err := fl.Windows(time.Second)
	if err != nil || len(list) != 5 {
		t.Fatalf("unexpected windows: %+v, err=%v", list, err)
	}
}
