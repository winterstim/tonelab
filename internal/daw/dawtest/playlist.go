package dawtest

import (
	"fmt"
	"strings"
	"time"

	"github.com/winterstim/tonelab/internal/daw"
)

var _ daw.PlaylistClient = (*Fake)(nil)

func (f *Fake) ensurePlaylist() []PlaylistTrack {
	if len(f.session.PlaylistTracks) == 0 {
		return []PlaylistTrack{{Name: "Track 1", Color: "#6E7880"}}
	}
	return f.session.PlaylistTracks
}

func (f *Fake) playlistPtr(track int) (*PlaylistTrack, error) {
	if track < 1 {
		return nil, fmt.Errorf("%w, got %d", daw.ErrInvalidPlaylistTrack, track)
	}
	if len(f.session.PlaylistTracks) == 0 {
		f.session.PlaylistTracks = f.ensurePlaylist()
	}
	if track > len(f.session.PlaylistTracks) {
		return nil, daw.ErrValueUnknown
	}
	return &f.session.PlaylistTracks[track-1], nil
}

func playlistModel(idx int, pt PlaylistTrack) daw.PlaylistTrack {
	color := pt.Color
	if color == "" {
		color = "#6E7880"
	}
	return daw.PlaylistTrack{
		Number:   idx,
		Name:     pt.Name,
		Color:    strings.ToUpper(color),
		Muted:    pt.Muted,
		Soloed:   pt.Soloed,
		Selected: pt.Selected,
	}
}

// PlaylistTracks reads a bounded page of simulated playlist tracks.
func (f *Fake) PlaylistTracks(offset, limit int, timeout time.Duration) (daw.PlaylistPage, error) {
	if offset < 0 {
		return daw.PlaylistPage{}, fmt.Errorf("%w: offset must be >= 0", daw.ErrValueOutOfRange)
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 100 {
		limit = 100
	}
	if err := f.delay(timeout); err != nil {
		return daw.PlaylistPage{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	list := f.ensurePlaylist()
	total := len(list)
	if offset >= total {
		return daw.PlaylistPage{Total: total, Offset: offset, Tracks: []daw.PlaylistTrack{}}, nil
	}
	end := min(total, offset+limit)
	out := make([]daw.PlaylistTrack, 0, end-offset)
	for i := offset; i < end; i++ {
		out = append(out, playlistModel(i+1, list[i]))
	}
	return daw.PlaylistPage{Total: total, Offset: offset, Tracks: out}, nil
}

// PlaylistTrack returns one 1-based playlist track header.
func (f *Fake) PlaylistTrack(track int, timeout time.Duration) (daw.PlaylistTrack, error) {
	if track < 1 {
		return daw.PlaylistTrack{}, fmt.Errorf("%w, got %d", daw.ErrInvalidPlaylistTrack, track)
	}
	if err := f.delay(timeout); err != nil {
		return daw.PlaylistTrack{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	pt, err := f.playlistPtr(track)
	if err != nil {
		return daw.PlaylistTrack{}, err
	}
	return playlistModel(track, *pt), nil
}

// SetPlaylistTrackName sets a playlist track name.
func (f *Fake) SetPlaylistTrackName(track int, name string) error {
	return f.setPlaylist(track, func(pt *PlaylistTrack) {
		if strings.TrimSpace(name) == "" {
			pt.Name = fmt.Sprintf("Track %d", track)
			return
		}
		pt.Name = name
	})
}

// SetPlaylistTrackColor sets a playlist track #RRGGBB color.
func (f *Fake) SetPlaylistTrackColor(track int, colorHex string) error {
	bgr, err := daw.ParseHexColor(colorHex)
	if err != nil {
		return err
	}
	normalized := daw.FormatHexColor(bgr)
	return f.setPlaylist(track, func(pt *PlaylistTrack) { pt.Color = normalized })
}

// SetPlaylistTrackMute sets a playlist track mute state.
func (f *Fake) SetPlaylistTrackMute(track int, muted bool) error {
	return f.setPlaylist(track, func(pt *PlaylistTrack) { pt.Muted = muted })
}

// SetPlaylistTrackSolo sets a playlist track solo state.
func (f *Fake) SetPlaylistTrackSolo(track int, soloed bool) error {
	return f.setPlaylist(track, func(pt *PlaylistTrack) { pt.Soloed = soloed })
}

// SetPlaylistTrackSelected sets a playlist track selection state.
func (f *Fake) SetPlaylistTrackSelected(track int, selected bool) error {
	return f.setPlaylist(track, func(pt *PlaylistTrack) { pt.Selected = selected })
}

func (f *Fake) setPlaylist(track int, apply func(*PlaylistTrack)) error {
	if track < 1 {
		return fmt.Errorf("%w, got %d", daw.ErrInvalidPlaylistTrack, track)
	}
	f.reply()
	f.mu.Lock()
	defer f.mu.Unlock()
	pt, err := f.playlistPtr(track)
	if err != nil {
		return err
	}
	f.snapshot()
	apply(pt)
	return nil
}
