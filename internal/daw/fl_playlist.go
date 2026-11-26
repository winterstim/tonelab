package daw

import (
	"fmt"
	"time"
)

var _ PlaylistClient = (*FLStudio)(nil)

func validatePlaylistTrack(track int) error {
	if track < 1 {
		return fmt.Errorf("%w, got %d", ErrInvalidPlaylistTrack, track)
	}
	return nil
}

// PlaylistTracks reads a bounded slice of playlist tracks to stay within MIDI
// SysEx size limits even when FL reports 500 tracks.
func (f *FLStudio) PlaylistTracks(offset, limit int, timeout time.Duration) (PlaylistPage, error) {
	if offset < 0 {
		return PlaylistPage{}, fmt.Errorf("%w: offset must be >= 0", ErrValueOutOfRange)
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 100 {
		limit = 100
	}
	reply, err := f.ask(timeout, map[string]any{"op": "pllist", "offset": offset, "limit": limit})
	if err != nil {
		return PlaylistPage{}, err
	}
	total, _ := numeric(reply["total"])
	rawList, _ := reply["tracks"].([]any)
	tracks := make([]PlaylistTrack, 0, len(rawList))
	for _, item := range rawList {
		entry, _ := item.(map[string]any)
		tracks = append(tracks, decodeFLPlaylistTrack(entry))
	}
	return PlaylistPage{Total: int(total), Offset: offset, Tracks: tracks}, nil
}

// PlaylistTrack returns one 1-based playlist track header.
func (f *FLStudio) PlaylistTrack(track int, timeout time.Duration) (PlaylistTrack, error) {
	if err := validatePlaylistTrack(track); err != nil {
		return PlaylistTrack{}, err
	}
	reply, err := f.ask(timeout, map[string]any{"op": "plget", "track": track})
	if err != nil {
		return PlaylistTrack{}, err
	}
	return decodeFLPlaylistTrack(reply), nil
}

// SetPlaylistTrackName renames one 1-based playlist track.
func (f *FLStudio) SetPlaylistTrackName(track int, name string) error {
	return f.setPlaylistField(track, "name", name)
}

// SetPlaylistTrackColor sets one 1-based playlist track's #RRGGBB color.
func (f *FLStudio) SetPlaylistTrackColor(track int, colorHex string) error {
	bgr, err := ParseHexColor(colorHex)
	if err != nil {
		return err
	}
	return f.setPlaylistField(track, "color", bgr)
}

// SetPlaylistTrackMute sets mute state on one 1-based playlist track.
func (f *FLStudio) SetPlaylistTrackMute(track int, muted bool) error {
	return f.setPlaylistField(track, "mute", muted)
}

// SetPlaylistTrackSolo sets solo state on one 1-based playlist track.
func (f *FLStudio) SetPlaylistTrackSolo(track int, soloed bool) error {
	return f.setPlaylistField(track, "solo", soloed)
}

// SetPlaylistTrackSelected sets selection state on one 1-based playlist track.
func (f *FLStudio) SetPlaylistTrackSelected(track int, selected bool) error {
	return f.setPlaylistField(track, "selected", selected)
}

func (f *FLStudio) setPlaylistField(track int, param string, value any) error {
	if err := validatePlaylistTrack(track); err != nil {
		return err
	}
	_, err := f.ask(flReplyTimeout, map[string]any{"op": "plset", "track": track, "param": param, "value": value})
	return err
}

func decodeFLPlaylistTrack(entry map[string]any) PlaylistTrack {
	num, _ := numeric(entry["n"])
	name, _ := entry["name"].(string)
	colorInt, _ := numeric(entry["color"])
	muted, _ := entry["muted"].(bool)
	soloed, _ := entry["soloed"].(bool)
	selected, _ := entry["selected"].(bool)
	return PlaylistTrack{
		Number:   int(num),
		Name:     name,
		Color:    FormatHexColor(int(colorInt)),
		Muted:    muted,
		Soloed:   soloed,
		Selected: selected,
	}
}
