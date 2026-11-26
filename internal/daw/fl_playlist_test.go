package daw_test

import (
	"testing"
	"time"
)

func (f *fakeFL) handlePlaylist(op string, r map[string]any) map[string]any {
	total := len(f.plTracks)
	if op == "pllist" {
		offset := max(0, int(r["offset"].(float64)))
		limit := max(1, min(100, int(r["limit"].(float64))))
		end := min(total, offset+limit)
		list := make([]map[string]any, 0, end-offset)
		for i := offset + 1; i <= end; i++ {
			list = append(list, f.playlistMap(i))
		}
		return map[string]any{"total": total, "tracks": list}
	}
	idx := int(r["track"].(float64))
	if idx < 1 || idx > total {
		return map[string]any{"error": "no such playlist track"}
	}
	if op == "plget" {
		return f.playlistMap(idx)
	}
	if op == "plset" {
		pt := &f.plTracks[idx-1]
		switch r["param"] {
		case "name":
			pt.name, _ = r["value"].(string)
		case "color":
			pt.color = int(r["value"].(float64)) & 0xFFFFFF
		case "mute":
			pt.muted, _ = r["value"].(bool)
		case "solo":
			pt.soloed, _ = r["value"].(bool)
		case "selected":
			pt.selected, _ = r["value"].(bool)
		default:
			return map[string]any{"error": "no such playlist parameter"}
		}
		return map[string]any{"ok": true}
	}
	return map[string]any{"error": "unknown playlist op"}
}

func (f *fakeFL) playlistMap(idx int) map[string]any {
	pt := f.plTracks[idx-1]
	return map[string]any{
		"n":        idx,
		"name":     pt.name,
		"color":    pt.color,
		"muted":    pt.muted,
		"soloed":   pt.soloed,
		"selected": pt.selected,
	}
}

func TestFLStudioPlaylistPaginationAndSelection(t *testing.T) {
	fl, _ := newFL(t)
	page, err := fl.PlaylistTracks(1, 1, time.Second)
	if err != nil || page.Total != 2 || len(page.Tracks) != 1 || page.Tracks[0].Number != 2 {
		t.Fatalf("unexpected page: %+v, err=%v", page, err)
	}
	if err := fl.SetPlaylistTrackSelected(2, true); err != nil {
		t.Fatal(err)
	}
	got, err := fl.PlaylistTrack(2, time.Second)
	if err != nil || !got.Selected {
		t.Fatalf("expected selected track 2, got %+v, err=%v", got, err)
	}
}
