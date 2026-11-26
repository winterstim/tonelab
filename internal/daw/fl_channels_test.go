package daw_test

import (
	"math"
	"testing"
	"time"

	"github.com/winterstim/tonelab/internal/daw"
)

func (f *fakeFL) handleChannels(op string, r map[string]any) map[string]any {
	if op == "chlist" {
		list := make([]map[string]any, 0, len(f.channels))
		for i := range f.channels {
			list = append(list, f.channelMap(i))
		}
		return map[string]any{"channels": list}
	}
	ch := int(r["channel"].(float64))
	if ch < 0 || ch >= len(f.channels) {
		return map[string]any{"error": "no such channel"}
	}
	switch op {
	case "chget":
		return f.channelMap(ch)
	case "chset":
		return f.setFakeChannel(ch, r)
	case "chstepsget":
		return f.getFakeChannelSteps(ch, r)
	case "chstepsset":
		return f.setFakeChannelSteps(ch, r)
	case "chquantize", "cheditor":
		return map[string]any{"ok": true}
	default:
		return map[string]any{"error": "unknown channel op"}
	}
}

func (f *fakeFL) channelMap(i int) map[string]any {
	c := f.channels[i]
	return map[string]any{
		"n":            i + 1,
		"name":         c.name,
		"type":         c.ctype,
		"type_name":    "sampler",
		"target_track": c.targetTrack,
		"color":        c.color,
		"volume":       c.volume,
		"volume_db":    daw.VolumeDB(c.volume),
		"pan":          c.pan,
		"pitch":        c.pitch,
		"pitch_cents":  c.cents,
		"muted":        c.muted,
		"soloed":       c.soloed,
		"selected":     c.selected,
	}
}

func (f *fakeFL) setFakeChannel(ch int, r map[string]any) map[string]any {
	c := &f.channels[ch]
	switch r["param"] {
	case "name":
		c.name, _ = r["value"].(string)
	case "color":
		c.color = int(r["value"].(float64)) & 0xFFFFFF
	case "target_track":
		t := int(r["value"].(float64))
		if t < 0 || t >= len(f.tracks) {
			return map[string]any{"error": "no such track"}
		}
		c.targetTrack = t
	case "volume":
		c.volume, _ = r["value"].(float64)
	case "pan":
		c.pan, _ = r["value"].(float64)
	case "pitch":
		v, _ := r["value"].(float64)
		if int(r["mode"].(float64)) == 1 {
			c.cents = int(math.Round(v))
			c.pitch = math.Max(-1, math.Min(1, v/200.0))
		} else {
			c.pitch = v
			c.cents = int(math.Round(v * 200))
		}
	case "mute":
		c.muted, _ = r["value"].(bool)
	case "solo":
		c.soloed, _ = r["value"].(bool)
	case "selected":
		if excl, _ := r["exclusive"].(bool); excl {
			for i := range f.channels {
				f.channels[i].selected = i == ch
			}
		} else {
			c.selected, _ = r["value"].(bool)
		}
	}
	return map[string]any{"ok": true}
}

func (f *fakeFL) getFakeChannelSteps(ch int, r map[string]any) map[string]any {
	pat := int(0)
	if v, ok := r["pattern"].(float64); ok {
		pat = int(v)
	}
	if pat > 0 && pat != f.pattern {
		return map[string]any{"error": "switch to pattern first"}
	}
	n := 16
	if v, ok := r["steps"].(float64); ok {
		n = int(v)
	}
	grid := f.channels[ch].steps[f.pattern]
	steps := make([]map[string]any, 0, n)
	for i := 0; i < n; i++ {
		steps = append(steps, map[string]any{"step": i + 1, "on": grid[i]})
	}
	return map[string]any{"channel": ch + 1, "pattern": f.pattern, "steps": steps}
}

func (f *fakeFL) setFakeChannelSteps(ch int, r map[string]any) map[string]any {
	if v, ok := r["pattern"].(float64); ok && int(v) > 0 {
		pat := int(v)
		if pat > f.patterns {
			return map[string]any{"error": "no such pattern"}
		}
		f.pattern = pat
	}
	if f.channels[ch].steps[f.pattern] == nil {
		f.channels[ch].steps[f.pattern] = map[int]bool{}
	}
	rawSteps, _ := r["steps"].([]any)
	for _, raw := range rawSteps {
		item := raw.(map[string]any)
		pos := int(item["step"].(float64)) - 1
		f.channels[ch].steps[f.pattern][pos], _ = item["on"].(bool)
	}
	return map[string]any{"ok": true}
}

func TestFLStudioChannelStepBatchingAndColor(t *testing.T) {
	fl, fake := newFL(t)
	steps := []daw.StepBit{
		{Step: 1, On: true},
		{Step: 5, On: true},
		{Step: 9, On: true},
		{Step: 13, On: true},
	}
	fake.mu.Lock()
	beforeSent := len(fake.sent)
	fake.mu.Unlock()
	if err := fl.SetChannelSteps(1, 1, steps); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	sentOps := append([]string(nil), fake.sent[beforeSent:]...)
	fake.mu.Unlock()
	if len(sentOps) != 1 || sentOps[0] != "chstepsset" {
		t.Fatalf("expected single chstepsset sysex op for batch, got %v", sentOps)
	}
	grid, err := fl.ChannelSteps(1, 1, 16, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []int{0, 4, 8, 12} {
		if !grid.Steps[want].On {
			t.Fatalf("step %d should be on: %+v", want+1, grid.Steps)
		}
	}
	if err := fl.SetChannelColor(1, "#1234AB"); err != nil {
		t.Fatal(err)
	}
	ch, err := fl.Channel(1, time.Second)
	if err != nil || ch.Color != "#1234AB" {
		t.Fatalf("color mismatch: %+v, err=%v", ch, err)
	}
}
