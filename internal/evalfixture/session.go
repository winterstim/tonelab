package evalfixture

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/winterstim/tonelab/internal/daw/dawtest"
)

func LoadSession(root, name string) (*dawtest.Fake, error) {
	if name == "" || filepath.Base(name) != name {
		return nil, fmt.Errorf("invalid session name %q", name)
	}
	if filepath.Ext(name) == "" {
		name += ".json"
	}
	return LoadFile(filepath.Join(root, "sessions", name))
}

func LoadFile(path string) (*dawtest.Fake, error) {
	name := filepath.Base(path)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var fixture struct {
		Playing     bool
		Unconfirmed bool
		PanScale    string `json:"pan_scale"`
		Tracks      []struct {
			Number      int
			Name        string
			Volume, Pan float64
			Mute, Solo  bool
			Sends       map[string]float64
			Plugins     []struct {
				Name   string
				Params map[string]float64
			}
		}
	}
	if err := json.Unmarshal(data, &fixture); err != nil {
		return nil, err
	}
	if len(fixture.Tracks) == 0 {
		return nil, fmt.Errorf("%s has no tracks", name)
	}
	ids := map[string]int{}
	for i, t := range fixture.Tracks {
		if t.Number != i+1 || t.Name == "" || ids[t.Name] != 0 {
			return nil, fmt.Errorf("%s: invalid or duplicate track %q", name, t.Name)
		}
		ids[t.Name] = t.Number
	}
	session := dawtest.Session{Playing: fixture.Playing, Unconfirmed: fixture.Unconfirmed}
	for _, t := range fixture.Tracks {
		track := dawtest.Track{Name: t.Name, Volume: t.Volume, Pan: t.Pan, Mute: t.Mute, Solo: t.Solo, Sends: map[string]float64{}}
		// The fake stores pan in FL's native -1..1 scale. Fixtures without
		// pan_scale "fl_native" use the 0..1 scale of the client.
		if !strings.HasPrefix(fixture.PanScale, "fl_native") {
			track.Pan = track.Pan*2 - 1
		}
		for dest, v := range t.Sends {
			if ids[dest] == 0 {
				return nil, fmt.Errorf("%s: unknown send destination %q", name, dest)
			}
			track.Sends[strconv.Itoa(ids[dest])] = v
		}
		for _, p := range t.Plugins {
			plugin := dawtest.Plugin{Name: p.Name}
			names := make([]string, 0, len(p.Params))
			for n := range p.Params {
				names = append(names, n)
			}
			sort.Strings(names)
			for _, n := range names {
				plugin.Params = append(plugin.Params, dawtest.Param{Name: n, Value: p.Params[n]})
			}
			track.Plugins = append(track.Plugins, plugin)
		}
		session.Tracks = append(session.Tracks, track)
	}
	return dawtest.NewSession(session), nil
}
