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

// LoadSession decodes a session from a local fixture file.
func LoadSession(root, name string) (*dawtest.Fake, error) {
	if name == "" || filepath.Base(name) != name {
		return nil, fmt.Errorf("invalid session name %q", name)
	}
	if filepath.Ext(name) == "" {
		name += ".json"
	}
	return LoadFile(filepath.Join(root, "sessions", name))
}

type sessionFixture struct {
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

// LoadFile opens a scenario session file and converts it to the fake DAW format.
func LoadFile(path string) (*dawtest.Fake, error) {
	name := filepath.Base(path)
	data, err := os.ReadFile(path) // #nosec G304 -- The local eval runner supplies the fixture path.
	if err != nil {
		return nil, err
	}
	var fixture sessionFixture
	if err := json.Unmarshal(data, &fixture); err != nil {
		return nil, err
	}
	ids, err := fixtureTrackIDs(name, fixture)
	if err != nil {
		return nil, err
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
			track.Plugins = append(track.Plugins, sessionPlugin(p.Name, p.Params))
		}
		session.Tracks = append(session.Tracks, track)
	}
	return dawtest.NewSession(session), nil
}

func fixtureTrackIDs(name string, fixture sessionFixture) (map[string]int, error) {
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
	return ids, nil
}

func sessionPlugin(name string, params map[string]float64) dawtest.Plugin {
	plugin := dawtest.Plugin{Name: name}
	names := make([]string, 0, len(params))
	for n := range params {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		plugin.Params = append(plugin.Params, dawtest.Param{Name: n, Value: params[n]})
	}
	return plugin
}
