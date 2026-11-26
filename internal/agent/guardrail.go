package agent

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"sync"

	"github.com/winterstim/tonelab/internal/daw"
)

// DefaultMaxUnnamedTracks caps how many distinct unnamed tracks one turn may
// mutate before stopping to ask the user which tracks they meant.
const DefaultMaxUnnamedTracks = 4

// unnamedTrackPattern matches generic DAW default track names such as FL
// Studio's "Insert N" or generic "Track N" (case-insensitive).
var unnamedTrackPattern = regexp.MustCompile(`(?i)^(?:insert|track)(?:\s*#?\s*\d+)?$`)

var unnamedChannelPattern = regexp.MustCompile(`(?i)^(?:channel|sampler)(?:\s*#?\s*\d+)?$`)

// IsUnnamedTrackName reports whether a track name is blank or a generic default
// track name rather than a user-assigned track name. "Master" is always named.
func IsUnnamedTrackName(name string) bool {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return true
	}
	if strings.EqualFold(trimmed, "master") {
		return false
	}
	return unnamedTrackPattern.MatchString(trimmed)
}

// IsUnnamedChannelName reports whether a channel rack name is blank or a generic
// default such as "Channel 1" or "Sampler".
func IsUnnamedChannelName(name string) bool {
	trimmed := strings.TrimSpace(name)
	return trimmed == "" || unnamedChannelPattern.MatchString(trimmed)
}

type unnamedGuardKey struct{}

type unnamedTrackGuard struct {
	mu             sync.Mutex
	limit          int
	tracks         map[int]struct{}
	channels       map[int]struct{}
	playlistTracks map[int]struct{}
	names          map[int]string
	channelNames   map[int]string
	playlistNames  map[int]string
	loaded         bool
	chanLoaded     bool
}

func newUnnamedTrackGuard(limit int) *unnamedTrackGuard {
	if limit <= 0 {
		limit = DefaultMaxUnnamedTracks
	}
	return &unnamedTrackGuard{
		limit:          limit,
		tracks:         map[int]struct{}{},
		channels:       map[int]struct{}{},
		playlistTracks: map[int]struct{}{},
		playlistNames:  map[int]string{},
	}
}

func withUnnamedTrackGuard(ctx context.Context, limit int) context.Context {
	return context.WithValue(ctx, unnamedGuardKey{}, newUnnamedTrackGuard(limit))
}

func (c Config) maxUnnamedTracks() int {
	if c.MaxUnnamedTracks <= 0 {
		return DefaultMaxUnnamedTracks
	}
	return c.MaxUnnamedTracks
}

func (t *Tools) unnamedGuard(ctx context.Context) *unnamedTrackGuard {
	if g, ok := ctx.Value(unnamedGuardKey{}).(*unnamedTrackGuard); ok && g != nil {
		return g
	}
	t.unnamedMu.Lock()
	defer t.unnamedMu.Unlock()
	if t.unnamed == nil {
		t.unnamed = newUnnamedTrackGuard(DefaultMaxUnnamedTracks)
	}
	return t.unnamed
}

func (t *Tools) resolveTrackName(g *unnamedTrackGuard, trackID int) string {
	g.mu.Lock()
	loaded := g.loaded
	name := g.names[trackID]
	g.mu.Unlock()
	if loaded {
		return name
	}

	names := map[int]string{}
	if source, ok := t.daw.(lister); ok {
		if tracks, err := source.Tracks(listTimeout); err == nil {
			for _, track := range tracks {
				names[track.Number] = asName(track.Name)
			}
		}
	}
	if len(names) == 0 {
		t.knownMu.Lock()
		for _, track := range t.known {
			names[track.Number] = track.Name
		}
		t.knownMu.Unlock()
	}

	g.mu.Lock()
	if !g.loaded {
		g.names = names
		g.loaded = true
	}
	name = g.names[trackID]
	g.mu.Unlock()
	return name
}

// guardUnnamedTrack enforces the per-turn limit on distinct unnamed tracks
// mutated. Named tracks (including Master) and repeated mutations to an already
// recorded unnamed track pass without consuming additional budget.
func (t *Tools) guardUnnamedTrack(ctx context.Context, trackID int) *Result {
	if trackID < 1 {
		return nil
	}
	g := t.unnamedGuard(ctx)
	return guardUnnamedEntry(g, g.tracks, trackID, IsUnnamedTrackName(t.resolveTrackName(g, trackID)),
		"unnamed_track_limit", "track", "tracks")
}

// guardUnnamedChannel enforces the per-turn limit on distinct unnamed channels
// mutated in the channel rack.
func (t *Tools) guardUnnamedChannel(ctx context.Context, channelID int) *Result {
	if channelID < 1 {
		return nil
	}
	g := t.unnamedGuard(ctx)
	return guardUnnamedEntry(g, g.channels, channelID, IsUnnamedChannelName(t.resolveChannelName(g, channelID)),
		"unnamed_channel_limit", "channel", "channels")
}

// guardUnnamedPlaylistTrack enforces the per-turn limit on distinct unnamed
// playlist tracks mutated.
func (t *Tools) guardUnnamedPlaylistTrack(ctx context.Context, trackID int) *Result {
	if trackID < 1 {
		return nil
	}
	g := t.unnamedGuard(ctx)
	return guardUnnamedEntry(g, g.playlistTracks, trackID, IsUnnamedTrackName(t.resolvePlaylistTrackName(g, trackID)),
		"unnamed_playlist_track_limit", "playlist track", "playlist tracks")
}

func (t *Tools) resolvePlaylistTrackName(g *unnamedTrackGuard, trackID int) string {
	g.mu.Lock()
	name, cached := g.playlistNames[trackID]
	g.mu.Unlock()
	if cached {
		return name
	}
	if source, ok := t.daw.(daw.PlaylistClient); ok {
		if pt, err := source.PlaylistTrack(trackID, readTimeout); err == nil {
			name = asName(pt.Name)
		}
	}
	g.mu.Lock()
	if g.playlistNames == nil {
		g.playlistNames = map[int]string{}
	}
	g.playlistNames[trackID] = name
	g.mu.Unlock()
	return name
}

func (t *Tools) resolveChannelName(g *unnamedTrackGuard, channelID int) string {
	g.mu.Lock()
	loaded := g.chanLoaded
	name := g.channelNames[channelID]
	g.mu.Unlock()
	if loaded {
		return name
	}
	names := map[int]string{}
	if source, ok := t.daw.(daw.ChannelClient); ok {
		if list, err := source.Channels(listTimeout); err == nil {
			for _, ch := range list {
				names[ch.Number] = asName(ch.Name)
			}
		}
	}
	g.mu.Lock()
	if !g.chanLoaded {
		g.channelNames = names
		g.chanLoaded = true
	}
	name = g.channelNames[channelID]
	g.mu.Unlock()
	return name
}

func guardUnnamedEntry(g *unnamedTrackGuard, seen map[int]struct{}, id int, unnamed bool, code, singular, plural string) *Result {
	if !unnamed {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, already := seen[id]; already {
		return nil
	}
	limit := g.limit
	if limit <= 0 {
		limit = DefaultMaxUnnamedTracks
	}
	if len(seen) >= limit {
		res := failure(code, fmt.Sprintf(
			"Stopped before mutating %s %d: this request would modify more than %d unnamed %s. Ask the user which specific %s they meant before making further changes.",
			singular, id, limit, plural, plural,
		))
		return &res
	}
	seen[id] = struct{}{}
	return nil
}
