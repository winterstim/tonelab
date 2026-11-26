package dawtest

import (
	"fmt"
	"maps"
	"slices"
	"strconv"

	"github.com/winterstim/tonelab/internal/daw"
)

// Snapshot returns the current DAW state keyed by resource and control name.
func (f *Fake) Snapshot() map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	values := map[string]any{"Transport/playing": f.playing}
	f.snapshotTracks(values)
	f.snapshotChannels(values)
	f.snapshotPatterns(values)
	f.snapshotPlaylist(values)
	f.snapshotArrangement(values)
	return values
}

func (f *Fake) snapshotArrangement(values map[string]any) {
	if f.session.LoopMode != "" || f.session.Position != 0 || len(f.session.Markers) > 0 ||
		f.session.TempoBPM != 0 || f.session.Recording || f.session.Metronome || f.session.Precount {
		values["Transport/position"] = f.session.Position
		mode := f.session.LoopMode
		if mode == "" {
			mode = daw.LoopSong
		}
		values["Transport/loop_mode"] = mode
		tempo := f.session.TempoBPM
		if tempo == 0 {
			tempo = 120
		}
		values["Transport/tempo_bpm"] = tempo
		values["Transport/recording"] = f.session.Recording
		values["Transport/metronome"] = f.session.Metronome
		values["Transport/precount"] = f.session.Precount
	}
	for i, m := range f.session.Markers {
		values[fmt.Sprintf("Marker:%d/name", i)] = m
	}
}

func (f *Fake) snapshotPlaylist(values map[string]any) {
	for i, pt := range f.session.PlaylistTracks {
		prefix := fmt.Sprintf("PlaylistTrack:%d/", i+1)
		values[prefix+"name"] = pt.Name
		values[prefix+"color"] = pt.Color
		values[prefix+"muted"] = pt.Muted
		values[prefix+"soloed"] = pt.Soloed
		values[prefix+"selected"] = pt.Selected
	}
}

func (f *Fake) snapshotPatterns(values map[string]any) {
	if len(f.session.Patterns) == 0 {
		return
	}
	active := f.currentPattern()
	for i, pat := range f.session.Patterns {
		prefix := fmt.Sprintf("Pattern:%d/", i+1)
		values[prefix+"name"] = pat.Name
		values[prefix+"color"] = pat.Color
		values[prefix+"selected"] = pat.Selected
		values[prefix+"active"] = i+1 == active
	}
}

func (f *Fake) snapshotTracks(values map[string]any) {
	for _, t := range f.session.Tracks {
		prefix := t.Name + "/"
		values[prefix+"volume"] = t.Volume
		values[prefix+"pan"] = (t.Pan + 1) / 2
		values[prefix+"mute"] = t.Mute
		values[prefix+"solo"] = t.Solo
		for i, dest := range f.session.Tracks {
			values[prefix+"send:"+dest.Name] = t.Sends[strconv.Itoa(i+1)]
		}
		for _, p := range t.Plugins {
			for _, v := range p.Params {
				values[prefix+"fx:"+p.Name+":"+v.Name] = v.Value
			}
		}
		snapshotTrackExtras(values, prefix, t)
	}
}

func snapshotTrackExtras(values map[string]any, prefix string, t Track) {
	if t.Color != "" || t.Armed || t.StereoSep != 0 || t.PolarityReversed || t.SwapChannels || t.SlotsDisabled || len(t.EQ) > 0 {
		values[prefix+"color"] = t.Color
		values[prefix+"armed"] = t.Armed
		values[prefix+"stereo_sep"] = (t.StereoSep + 1) / 2
		values[prefix+"polarity_reversed"] = t.PolarityReversed
		values[prefix+"swap_channels"] = t.SwapChannels
		values[prefix+"slots_enabled"] = !t.SlotsDisabled
		for i, band := range t.EQ {
			bPrefix := fmt.Sprintf("%seq:%d:", prefix, i+1)
			values[bPrefix+"gain"] = band.Gain
			values[bPrefix+"frequency"] = band.Frequency
			values[bPrefix+"bandwidth"] = band.Bandwidth
		}
	}
}

func (f *Fake) snapshotChannels(values map[string]any) {
	for _, ch := range f.session.Channels {
		prefix := "Channel:" + ch.Name + "/"
		values[prefix+"name"] = ch.Name
		values[prefix+"volume"] = ch.Volume
		values[prefix+"pan"] = (ch.Pan + 1) / 2
		values[prefix+"pitch"] = ch.Pitch
		values[prefix+"target_track"] = float64(ch.TargetTrack)
		values[prefix+"color"] = ch.Color
		values[prefix+"muted"] = ch.Muted
		values[prefix+"soloed"] = ch.Soloed
		values[prefix+"selected"] = ch.Selected
		grid := ch.Steps[1]
		for s := 1; s <= 16; s++ {
			values[fmt.Sprintf("%sstep:%d", prefix, s)] = grid[s]
		}
		for s, on := range grid {
			if s > 16 {
				values[fmt.Sprintf("%sstep:%d", prefix, s)] = on
			}
		}
	}
}

func cloneSession(session Session) Session {
	session.Tracks = slices.Clone(session.Tracks)
	for i := range session.Tracks {
		track := &session.Tracks[i]
		track.Sends = maps.Clone(track.Sends)
		track.Plugins = slices.Clone(track.Plugins)
		for j := range track.Plugins {
			plugin := &track.Plugins[j]
			plugin.Params = slices.Clone(plugin.Params)
		}
		track.EQ = slices.Clone(track.EQ)
	}
	session.Channels = slices.Clone(session.Channels)
	for i := range session.Channels {
		ch := &session.Channels[i]
		if ch.Steps != nil {
			copied := make(map[int]map[int]bool, len(ch.Steps))
			for pat, grid := range ch.Steps {
				copied[pat] = maps.Clone(grid)
			}
			ch.Steps = copied
		}
	}
	session.Patterns = slices.Clone(session.Patterns)
	session.PlaylistTracks = slices.Clone(session.PlaylistTracks)
	session.Markers = slices.Clone(session.Markers)
	return session
}
