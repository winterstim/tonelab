package agent

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"sync"
)

// DefaultMaxUnnamedTracks caps how many distinct unnamed tracks one turn may
// mutate before stopping to ask the user which tracks they meant.
const DefaultMaxUnnamedTracks = 4

// unnamedTrackPattern matches generic DAW default track names such as FL
// Studio's "Insert N" or generic "Track N" (case-insensitive).
var unnamedTrackPattern = regexp.MustCompile(`(?i)^(?:insert|track)(?:\s*#?\s*\d+)?$`)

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

type unnamedGuardKey struct{}

type unnamedTrackGuard struct {
	mu     sync.Mutex
	limit  int
	tracks map[int]struct{}
	names  map[int]string
	loaded bool
}

func newUnnamedTrackGuard(limit int) *unnamedTrackGuard {
	if limit <= 0 {
		limit = DefaultMaxUnnamedTracks
	}
	return &unnamedTrackGuard{
		limit:  limit,
		tracks: map[int]struct{}{},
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
	if !IsUnnamedTrackName(t.resolveTrackName(g, trackID)) {
		return nil
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if g.tracks == nil {
		g.tracks = map[int]struct{}{}
	}
	if _, already := g.tracks[trackID]; already {
		return nil
	}
	limit := g.limit
	if limit <= 0 {
		limit = DefaultMaxUnnamedTracks
	}
	if len(g.tracks) >= limit {
		res := failure("unnamed_track_limit", fmt.Sprintf(
			"Stopped before mutating track %d: this request would modify more than %d unnamed tracks. Ask the user which specific tracks they meant before making further changes.",
			trackID, limit,
		))
		return &res
	}
	g.tracks[trackID] = struct{}{}
	return nil
}
