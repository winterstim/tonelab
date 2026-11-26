package dawtest

import (
	"errors"
	"testing"
	"time"

	"github.com/winterstim/tonelab/internal/daw"
)

// AssertPlaylistContract verifies PlaylistClient behavior shared across real
// and simulated backends.
func AssertPlaylistContract(t *testing.T, client daw.PlaylistClient) {
	t.Helper()
	const timeout = 2 * time.Second

	if _, err := client.PlaylistTrack(0, timeout); !errors.Is(err, daw.ErrInvalidPlaylistTrack) {
		t.Fatalf("track 0: expected ErrInvalidPlaylistTrack, got %v", err)
	}
	if err := client.SetPlaylistTrackColor(1, "invalid"); !errors.Is(err, daw.ErrValueOutOfRange) {
		t.Fatalf("invalid playlist color: expected ErrValueOutOfRange, got %v", err)
	}
	page, err := client.PlaylistTracks(0, 10, timeout)
	if err != nil || page.Total < 1 || len(page.Tracks) < 1 {
		t.Fatalf("playlist tracks: %+v, err=%v", page, err)
	}
	orig := page.Tracks[0]
	for _, fn := range []func() error{
		func() error { return client.SetPlaylistTrackName(1, "Synths") },
		func() error { return client.SetPlaylistTrackColor(1, "#33AA77") },
		func() error { return client.SetPlaylistTrackMute(1, true) },
		func() error { return client.SetPlaylistTrackSolo(1, true) },
		func() error { return client.SetPlaylistTrackSelected(1, true) },
	} {
		if err := fn(); err != nil {
			t.Fatal(err)
		}
	}
	got, err := client.PlaylistTrack(1, timeout)
	if err != nil || got.Name != "Synths" || got.Color != "#33AA77" || !got.Muted || !got.Soloed || !got.Selected {
		t.Fatalf("unexpected playlist track: %+v, err=%v", got, err)
	}
	_ = client.SetPlaylistTrackName(1, orig.Name) //nolint:errcheck // Cleanup.
}
