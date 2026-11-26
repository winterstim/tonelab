package daw_test

import (
	"testing"
	"time"

	"github.com/winterstim/tonelab/internal/daw"
)

func (f *fakeFL) handleMarkers(op string, r map[string]any) map[string]any {
	switch op {
	case "markers":
		out := make([]map[string]any, 0, len(f.markers))
		for i, name := range f.markers {
			if name == "" {
				break
			}
			out = append(out, map[string]any{"index": i, "name": name})
		}
		return map[string]any{"markers": out}
	case "marker_add":
		name, _ := r["name"].(string)
		f.markers = append(f.markers, name)
		return map[string]any{"ok": true}
	case "marker_jump":
		delta := int(r["delta"].(float64))
		if delta == 0 {
			return map[string]any{"error": "delta must be non-zero"}
		}
		n := max(1, len(f.markers))
		f.markerIdx = max(0, min(n-1, f.markerIdx+delta))
		f.position = float64(f.markerIdx) / float64(n)
		return map[string]any{"ok": true}
	}
	return map[string]any{"error": "unknown marker op"}
}

func (f *fakeFL) handleTransportSet(op string, r map[string]any) map[string]any {
	switch op {
	case "trset_pos":
		f.position, _ = r["position"].(float64)
	case "trset_loop":
		mode, _ := r["mode"].(string)
		if mode != daw.LoopPattern && mode != daw.LoopSong {
			return map[string]any{"error": "invalid loop mode"}
		}
		f.loopMode = mode
	case "trset_speed":
		f.speed, _ = r["speed"].(float64)
	case "trset_rec":
		f.recording, _ = r["enabled"].(bool)
	case "trset_tempo":
		f.tempoBPM, _ = r["bpm"].(float64)
	case "trset_metro":
		f.metronome, _ = r["enabled"].(bool)
	case "trset_precount":
		f.precount, _ = r["enabled"].(bool)
	default:
		return map[string]any{"error": "unknown transport op"}
	}
	return map[string]any{"ok": true}
}

func TestFLStudioMarkersAndPosition(t *testing.T) {
	fl, _ := newFL(t)
	if err := fl.AddMarker("Bridge", nil); err != nil {
		t.Fatal(err)
	}
	markers, err := fl.Markers(time.Second)
	if err != nil || len(markers) == 0 || markers[len(markers)-1].Name != "Bridge" {
		t.Fatalf("unexpected markers: %+v, err=%v", markers, err)
	}
	if err := fl.SetSongPosition(0.6); err != nil {
		t.Fatal(err)
	}
	if err := fl.SetLoopMode(daw.LoopSong); err != nil {
		t.Fatal(err)
	}
	st, err := fl.TransportState(time.Second)
	if err != nil || st.Position != 0.6 || st.LoopMode != daw.LoopSong {
		t.Fatalf("unexpected transport state: %+v, err=%v", st, err)
	}
	if err := fl.SetTempo(142); err != nil {
		t.Fatal(err)
	}
	if err := fl.SetRecording(true); err != nil {
		t.Fatal(err)
	}
	if err := fl.SetMetronome(true); err != nil {
		t.Fatal(err)
	}
	if err := fl.SetPrecount(true); err != nil {
		t.Fatal(err)
	}
	st, err = fl.TransportState(time.Second)
	if err != nil || st.TempoBPM != 142 || !st.Recording || !st.Metronome || !st.Precount {
		t.Fatalf("unexpected transport extras: %+v, err=%v", st, err)
	}
}
