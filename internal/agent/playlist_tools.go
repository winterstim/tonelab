package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/winterstim/tonelab/internal/daw"
)

type playlistReadArgs struct {
	Action string `json:"action"`
	Track  int    `json:"playlist_track_id"`
	Cursor int    `json:"cursor"`
	Limit  int    `json:"limit"`
}

type playlistWriteArgs struct {
	Action  string  `json:"action"`
	Track   int     `json:"playlist_track_id"`
	Name    *string `json:"name"`
	Color   *string `json:"color"`
	Enabled *bool   `json:"enabled"`
}

func playlistDefinitions() []Tool {
	plProp := map[string]any{"type": "integer", "minimum": 1}
	return []Tool{
		{
			Name:        "playlist_read",
			Description: "Read 1-based playlist track headers. Action list returns a paginated slice (total, tracks, next_cursor); details returns one playlist track.",
			Effect:      Reads,
			ReturnType:  `{ total: number; offset: number; tracks: Array<PlaylistTrack>; next_cursor?: number } | PlaylistTrack`,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action":            map[string]any{"type": "string", "enum": []string{"list", "details"}},
					"playlist_track_id": plProp,
					"cursor":            map[string]any{"type": "integer", "minimum": 0},
					"limit":             map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
				},
				"required": []string{"action"},
			},
		},
		{
			Name:        "playlist_track",
			Description: "Modify a 1-based playlist track header (rename, #RRGGBB color, mute, solo, select).",
			Effect:      Changes,
			ReturnType:  `{ playlist_track_id: number; action: string; confirmed?: boolean; undoable: boolean; read_back?: PlaylistTrack }`,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action":            map[string]any{"type": "string", "enum": []string{"rename", "color", "mute", "solo", "select"}},
					"playlist_track_id": plProp,
					"name":              map[string]any{"type": "string"},
					"color":             map[string]any{"type": "string", "description": "Hex color as #RRGGBB"},
					"enabled":           map[string]any{"type": "boolean"},
				},
				"required": []string{"action", "playlist_track_id"},
			},
		},
	}
}

func (t *Tools) callPlaylistRead(args json.RawMessage) Result {
	source, ok := t.daw.(daw.PlaylistClient)
	if !ok {
		return failure("not_supported", "Playlist track access is unavailable.")
	}
	var v playlistReadArgs
	if json.Unmarshal(args, &v) != nil {
		return invalidArguments("Invalid playlist read arguments.")
	}
	switch v.Action {
	case "list":
		limit := v.Limit
		if limit <= 0 {
			limit = 50
		}
		if limit > 100 {
			limit = 100
		}
		page, err := source.PlaylistTracks(max(0, v.Cursor), limit, listTimeout)
		if err != nil {
			return failure("daw_command_failed", err.Error())
		}
		out := map[string]any{"total": page.Total, "offset": page.Offset, "tracks": page.Tracks}
		if page.Offset+len(page.Tracks) < page.Total {
			out["next_cursor"] = page.Offset + len(page.Tracks)
		}
		return Result{Value: out, UntrustedData: untrustedProjectDataNote}
	case "details":
		if v.Track < 1 {
			return invalidArguments("playlist_track_id >= 1 is required.")
		}
		pt, err := source.PlaylistTrack(v.Track, readTimeout)
		if err != nil {
			return failure("daw_command_failed", err.Error())
		}
		return Result{Value: pt, UntrustedData: untrustedProjectDataNote}
	default:
		return invalidArguments("Unknown playlist_read action.")
	}
}

func (t *Tools) callPlaylistWrite(ctx context.Context, args json.RawMessage) Result {
	source, ok := t.daw.(daw.PlaylistClient)
	if !ok {
		return failure("not_supported", "Playlist track access is unavailable.")
	}
	var v playlistWriteArgs
	if json.Unmarshal(args, &v) != nil || v.Track < 1 {
		return invalidArguments("Invalid playlist track arguments.")
	}
	if v.Action != "select" {
		if errRes := t.guardUnnamedPlaylistTrack(ctx, v.Track); errRes != nil {
			return *errRes
		}
	}
	spec, errRes := preparePlaylistWrite(v)
	if errRes != nil {
		return *errRes
	}
	if t.dryRun {
		return Result{Value: Planned{Description: fmt.Sprintf("%s playlist track %d", v.Action, v.Track)}}
	}
	prior, err := source.PlaylistTrack(v.Track, readTimeout)
	if err != nil {
		return failure("value_unknown", err.Error())
	}
	if err := spec.apply(source); err != nil {
		return failure("daw_command_failed", err.Error())
	}
	after, err := source.PlaylistTrack(v.Track, confirmTimeout)
	confirmed := err == nil && spec.matches(after)
	t.recordWrite(ctx, undoEntry{
		Track: v.Track,
		Param: fmt.Sprintf("playlist:%d:%s", v.Track, v.Action),
		Value: spec.oldValue(prior),
		restore: func(context.Context) bool {
			return spec.restore(source, prior)
		},
	})
	return Result{Value: map[string]any{
		"playlist_track_id": v.Track,
		"action":            v.Action,
		"confirmed":         confirmed,
		"undoable":          true,
		"read_back":         after,
	}, UntrustedData: untrustedProjectDataNote}
}

type playlistSpec struct {
	apply    func(daw.PlaylistClient) error
	matches  func(daw.PlaylistTrack) bool
	oldValue func(daw.PlaylistTrack) any
	restore  func(daw.PlaylistClient, daw.PlaylistTrack) bool
}

func preparePlaylistWrite(v playlistWriteArgs) (playlistSpec, *Result) {
	switch v.Action {
	case "rename":
		if v.Name == nil {
			res := invalidArguments("name is required.")
			return playlistSpec{}, &res
		}
		name := *v.Name
		return playlistSpec{
			apply:    func(c daw.PlaylistClient) error { return c.SetPlaylistTrackName(v.Track, name) },
			matches:  func(p daw.PlaylistTrack) bool { return name == "" || p.Name == name },
			oldValue: func(p daw.PlaylistTrack) any { return p.Name },
			restore: func(c daw.PlaylistClient, old daw.PlaylistTrack) bool {
				return c.SetPlaylistTrackName(v.Track, old.Name) == nil
			},
		}, nil
	case "color":
		hex, errRes := normalizeHexColorArg(v.Color)
		if errRes != nil {
			return playlistSpec{}, errRes
		}
		return playlistSpec{
			apply:    func(c daw.PlaylistClient) error { return c.SetPlaylistTrackColor(v.Track, hex) },
			matches:  func(p daw.PlaylistTrack) bool { return strings.EqualFold(p.Color, hex) },
			oldValue: func(p daw.PlaylistTrack) any { return p.Color },
			restore: func(c daw.PlaylistClient, old daw.PlaylistTrack) bool {
				return c.SetPlaylistTrackColor(v.Track, old.Color) == nil
			},
		}, nil
	case "mute", "solo", "select":
		return preparePlaylistBoolWrite(v)
	default:
		res := invalidArguments("Unknown playlist_track action.")
		return playlistSpec{}, &res
	}
}

func preparePlaylistBoolWrite(v playlistWriteArgs) (playlistSpec, *Result) {
	if v.Enabled == nil {
		res := invalidArguments("enabled boolean is required.")
		return playlistSpec{}, &res
	}
	on := *v.Enabled
	switch v.Action {
	case "mute":
		return playlistSpec{
			apply:    func(c daw.PlaylistClient) error { return c.SetPlaylistTrackMute(v.Track, on) },
			matches:  func(p daw.PlaylistTrack) bool { return p.Muted == on },
			oldValue: func(p daw.PlaylistTrack) any { return p.Muted },
			restore: func(c daw.PlaylistClient, old daw.PlaylistTrack) bool {
				return c.SetPlaylistTrackMute(v.Track, old.Muted) == nil
			},
		}, nil
	case "solo":
		return playlistSpec{
			apply:    func(c daw.PlaylistClient) error { return c.SetPlaylistTrackSolo(v.Track, on) },
			matches:  func(p daw.PlaylistTrack) bool { return p.Soloed == on },
			oldValue: func(p daw.PlaylistTrack) any { return p.Soloed },
			restore: func(c daw.PlaylistClient, old daw.PlaylistTrack) bool {
				return c.SetPlaylistTrackSolo(v.Track, old.Soloed) == nil
			},
		}, nil
	default:
		return playlistSpec{
			apply:    func(c daw.PlaylistClient) error { return c.SetPlaylistTrackSelected(v.Track, on) },
			matches:  func(p daw.PlaylistTrack) bool { return p.Selected == on },
			oldValue: func(p daw.PlaylistTrack) any { return p.Selected },
			restore: func(c daw.PlaylistClient, old daw.PlaylistTrack) bool {
				return c.SetPlaylistTrackSelected(v.Track, old.Selected) == nil
			},
		}, nil
	}
}
