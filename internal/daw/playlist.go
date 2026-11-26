package daw

import (
	"errors"
	"time"
)

// ErrInvalidPlaylistTrack indicates a playlist track index below 1 was provided.
var ErrInvalidPlaylistTrack = errors.New("playlist track number starts at 1")

// PlaylistTrack describes one 1-based track header in FL Studio's playlist.
type PlaylistTrack struct {
	Number   int    `json:"playlist_track_id"`
	Name     string `json:"name"`
	Color    string `json:"color"`
	Muted    bool   `json:"muted"`
	Soloed   bool   `json:"soloed"`
	Selected bool   `json:"selected"`
}

// PlaylistPage holds one bounded page of playlist tracks and total track count.
type PlaylistPage struct {
	Total  int             `json:"total"`
	Offset int             `json:"offset"`
	Tracks []PlaylistTrack `json:"tracks"`
}

// PlaylistClient exposes playlist track header inspection and editing.
type PlaylistClient interface {
	// PlaylistTracks reads a bounded page of playlist tracks starting at 0-based offset.
	PlaylistTracks(offset, limit int, timeout time.Duration) (PlaylistPage, error)
	// PlaylistTrack returns metadata for one 1-based playlist track.
	PlaylistTrack(track int, timeout time.Duration) (PlaylistTrack, error)
	// SetPlaylistTrackName renames one 1-based playlist track.
	SetPlaylistTrackName(track int, name string) error
	// SetPlaylistTrackColor sets one 1-based playlist track's #RRGGBB color.
	SetPlaylistTrackColor(track int, colorHex string) error
	// SetPlaylistTrackMute sets one playlist track's mute state.
	SetPlaylistTrackMute(track int, muted bool) error
	// SetPlaylistTrackSolo sets one playlist track's solo state.
	SetPlaylistTrackSolo(track int, soloed bool) error
	// SetPlaylistTrackSelected sets one playlist track's selection state.
	SetPlaylistTrackSelected(track int, selected bool) error
}
