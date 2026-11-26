package agent_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/winterstim/tonelab/internal/agent"
	"github.com/winterstim/tonelab/internal/daw/dawtest"
)

func TestPlaylistToolsUndoAndGuardrail(t *testing.T) {
	tracks := make([]dawtest.PlaylistTrack, 6)
	for i := range tracks {
		tracks[i] = dawtest.PlaylistTrack{Name: fmt.Sprintf("Track %d", i+1)}
	}
	fake := dawtest.NewSession(dawtest.Session{
		Tracks:         []dawtest.Track{{Name: "Master", Volume: 0.8}},
		PlaylistTracks: tracks,
	})
	tools := agent.NewTools(fake)
	sess := &agent.UndoSession{}
	ctx := sess.Context(t.Context())

	for i := 1; i <= 4; i++ {
		res := tools.CallMCP(ctx, "playlist_track", json.RawMessage(fmt.Sprintf(`{"action":"mute","playlist_track_id":%d,"enabled":true}`, i)))
		if res.Error != nil {
			t.Fatalf("playlist track %d failed: %+v", i, res)
		}
	}
	res := tools.CallMCP(ctx, "playlist_track", json.RawMessage(`{"action":"mute","playlist_track_id":5,"enabled":true}`))
	if res.Error == nil || res.Error.Code != "unnamed_playlist_track_limit" || !strings.Contains(res.Error.Message, "playlist tracks") {
		t.Fatalf("expected unnamed_playlist_track_limit, got %+v", res)
	}

	if undoRes := tools.CallMCP(ctx, "undo", json.RawMessage(`{}`)); undoRes.Error != nil {
		t.Fatalf("undo failed: %+v", undoRes)
	}
	pt4, err := fake.PlaylistTrack(4, time.Second)
	if err != nil || pt4.Muted {
		t.Fatalf("expected track 4 unmuted after undo, got %+v, err=%v", pt4, err)
	}
}
