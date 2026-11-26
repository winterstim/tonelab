package daw_test

import (
	"math"
	"testing"
	"time"
)

func (f *fakeFL) handleMixerExtra(op string, track int, r map[string]any) map[string]any {
	switch op {
	case "mixinfo":
		return map[string]any{
			"n":                 track,
			"name":              f.tracks[track],
			"color":             f.trColor[track],
			"armed":             f.trArmed[track],
			"stereo_sep":        f.trStereo[track],
			"polarity_reversed": f.trPolarity[track],
			"swap_channels":     f.trSwap[track],
			"slots_enabled":     !f.trSlotsOff[track],
		}
	case "mixset_extra":
		return f.setFakeMixerExtra(track, r)
	case "mixeq_get":
		bands := make([]map[string]any, 0, 3)
		for b := 0; b < 3; b++ {
			eq := f.trEQ[track][b]
			bands = append(bands, map[string]any{
				"band":         b + 1,
				"gain":         eq.gain,
				"gain_db":      (eq.gain - 0.5) * 36.0,
				"frequency":    eq.freq,
				"frequency_hz": 20.0 * math.Pow(1000.0, eq.freq),
				"bandwidth":    eq.bw,
			})
		}
		return map[string]any{"bands": bands}
	case "mixeq_set":
		return f.setFakeMixerEQ(track, r)
	case "mixlink":
		ch := int(r["channel"].(float64))
		if ch < 0 || ch >= len(f.channels) {
			return map[string]any{"error": "no such channel"}
		}
		f.channels[ch].targetTrack = track
		for i := range f.channels {
			f.channels[i].selected = i == ch
		}
		return map[string]any{"ok": true}
	}
	return map[string]any{"error": "unknown mixer op"}
}

func (f *fakeFL) setFakeMixerEQ(track int, r map[string]any) map[string]any {
	b := int(r["band"].(float64))
	if b < 0 || b >= 3 {
		return map[string]any{"error": "invalid EQ band"}
	}
	eq := &f.trEQ[track][b]
	if v, ok := r["gain"].(float64); ok {
		eq.gain = v
	}
	if v, ok := r["frequency"].(float64); ok {
		eq.freq = v
	}
	if v, ok := r["bandwidth"].(float64); ok {
		eq.bw = v
	}
	return map[string]any{"ok": true}
}

func (f *fakeFL) setFakeMixerExtra(track int, r map[string]any) map[string]any {
	switch r["param"] {
	case "name":
		f.tracks[track], _ = r["value"].(string)
	case "color":
		f.trColor[track] = int(r["value"].(float64)) & 0xFFFFFF
	case "armed":
		f.trArmed[track], _ = r["value"].(bool)
	case "stereo_sep":
		f.trStereo[track], _ = r["value"].(float64)
	case "polarity":
		f.trPolarity[track], _ = r["value"].(bool)
	case "swap_channels":
		f.trSwap[track], _ = r["value"].(bool)
	case "slots_enabled":
		on, _ := r["value"].(bool)
		f.trSlotsOff[track] = !on
	default:
		return map[string]any{"error": "no such mixer extra parameter"}
	}
	return map[string]any{"ok": true}
}

func TestFLStudioMixerExtrasAndEQ(t *testing.T) {
	fl, _ := newFL(t)
	gain := 0.8
	freq := 0.4
	if err := fl.SetMixerEQ(1, 1, &gain, &freq, nil); err != nil {
		t.Fatal(err)
	}
	bands, err := fl.MixerEQ(1, time.Second)
	if err != nil || len(bands) != 3 || math.Abs(bands[0].Gain-0.8) > 1e-6 || math.Abs(bands[0].Frequency-0.4) > 1e-6 {
		t.Fatalf("unexpected EQ: %+v, err=%v", bands, err)
	}
	if err := fl.LinkTrackToChannel(2, 1); err != nil {
		t.Fatal(err)
	}
	ch, err := fl.Channel(1, time.Second)
	if err != nil || ch.TargetTrack != 2 || !ch.Selected {
		t.Fatalf("expected channel 1 linked to track 2, got %+v, err=%v", ch, err)
	}
}
