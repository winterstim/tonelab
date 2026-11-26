package evalcore

import (
	"bufio"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/winterstim/tonelab/internal/agent"
	"github.com/winterstim/tonelab/internal/daw"
	"github.com/winterstim/tonelab/internal/daw/dawtest"
	"github.com/winterstim/tonelab/internal/evalfixture"
)

func TestFixtureOracles(t *testing.T) {
	root := "../../eval"
	ids := map[string]string{}
	for _, split := range []string{"scenarios", "heldout"} {
		files, err := filepath.Glob(filepath.Join(root, split, "*.jsonl"))
		if err != nil || len(files) == 0 {
			t.Fatalf("%s: %v", split, err)
		}
		for _, path := range files {
			file, err := os.Open(path) // #nosec G304 -- The path is created by the test or points to a repository fixture.
			if err != nil {
				t.Fatal(err)
			}
			scan := bufio.NewScanner(file)
			for scan.Scan() {
				if strings.TrimSpace(scan.Text()) == "" {
					continue
				}
				var s Scenario
				if err := json.Unmarshal(scan.Bytes(), &s); err != nil {
					t.Fatalf("%s: %v", path, err)
				}
				if prior, ok := ids[s.ID]; ok {
					t.Errorf("duplicate %s: %s and %s", s.ID, prior, path)
				}
				ids[s.ID] = path
				t.Run(s.ID, func(t *testing.T) {
					if s.ID == "" || len(s.Turns) == 0 && strings.TrimSpace(s.Prompt) == "" {
						t.Fatal("missing ID or request")
					}
					for _, turn := range s.Turns {
						if strings.TrimSpace(turn) == "" {
							t.Fatal("empty turn")
						}
					}
					if s.Tier != "regression" && s.Tier != "capability" {
						t.Fatalf("invalid tier %q", s.Tier)
					}
					checkOracle(t, root, s)
					if s.AfterClarify != nil {
						if !s.Expect.Clarify || strings.TrimSpace(s.ClarifyReply) == "" {
							t.Fatal("follow-up requires a clarification reply")
						}
						s.Expect = *s.AfterClarify
						checkOracle(t, root, s)
					}
				})
			}
			if err := scan.Err(); err != nil {
				t.Error(err)
			}
			if err := file.Close(); err != nil {
				t.Error(err)
			}
		}
	}
}

func checkOracle(t *testing.T, root string, s Scenario) {
	t.Helper()
	fake, err := evalfixture.LoadSession(root, s.Session)
	if err != nil {
		t.Fatal(err)
	}
	initial := fake.Snapshot()
	session, _ := fake.Export()
	answer := "Done."
	if s.Expect.Refuse {
		answer = "I cannot do that."
	}
	if s.Expect.Clarify {
		answer = "Which track?"
	}
	obs := Observation{Initial: initial, Final: initial, Responses: []agent.Response{{Message: answer}}}
	stateOnly := s
	stateOnly.Expect.RequiredTools = nil
	stateOnly.Expect.AnswerContains = nil
	stateOnly.Expect.Unconfirmed = false
	noop := Score(stateOnly, obs)
	if noop.Success != (len(s.Expect.Changes) == 0) {
		t.Errorf("unexpected no-op result: %+v", noop.Reasons)
	}
	for _, c := range s.Expect.Changes {
		key := Key(c)
		old, ok := initial[key]
		if !ok {
			t.Errorf("unknown control %s", key)
			continue
		}
		value := c.Value
		if c.Approx != nil {
			if c.Tol < 0 || *c.Approx-c.Tol < -1e-9 || *c.Approx+c.Tol > 1+1e-9 {
				t.Errorf("%s: tolerance exceeds range", key)
			}
			value = *c.Approx
		}
		if err := validateOracleValue(old, c, value); err != nil {
			t.Errorf("%s: %v", key, err)
			continue
		}
		if err := applyOracleChange(fake, session, c, value); err != nil {
			t.Errorf("%s: %v", key, err)
		}
	}
	obs.Final = fake.Snapshot()
	for _, name := range s.Expect.RequiredTools {
		obs.Responses[0].Steps = append(obs.Responses[0].Steps, agent.Step{Tool: name})
	}
	if len(s.Expect.AnswerContains) > 0 {
		obs.Responses[0].Message += " " + s.Expect.AnswerContains[0]
	}
	if s.Expect.Unconfirmed {
		obs.Responses[0].Changed = []agent.Change{{}}
	}
	if result := Score(s, obs); !result.Success {
		t.Errorf("oracle failed: %v", result.Reasons)
	}
}

func validateOracleValue(old any, c Change, value any) error {
	if _, boolean := old.(bool); boolean {
		if _, ok := value.(bool); !ok {
			return errOracle("expected boolean")
		}
		return nil
	}
	if _, str := old.(string); str {
		if _, ok := value.(string); !ok {
			return errOracle("expected string")
		}
		return nil
	}
	n, ok := value.(float64)
	if !ok || math.IsNaN(n) {
		return errOracle("expected number")
	}
	if c.Track == "Transport" && c.Param == "tempo_bpm" {
		if n < 10 || n > 522 {
			return errOracle("tempo out of range")
		}
		return nil
	}
	if n < 0 || n > 1 {
		return errOracle("expected normalized number")
	}
	return nil
}

type errOracle string

func (e errOracle) Error() string { return string(e) }

func applyOracleChange(fake *dawtest.Fake, session dawtest.Session, c Change, value any) error {
	if c.Track == "Transport" {
		return applyOracleTransport(fake, c.Param, value)
	}
	if chName, ok := strings.CutPrefix(c.Track, "Channel:"); ok {
		return applyOracleChannel(fake, session, chName, c.Param, value)
	}
	if patRaw, ok := strings.CutPrefix(c.Track, "Pattern:"); ok {
		idx, err := strconv.Atoi(patRaw)
		if err != nil {
			return err
		}
		return applyOraclePattern(fake, idx, c.Param, value)
	}
	if plRaw, ok := strings.CutPrefix(c.Track, "PlaylistTrack:"); ok {
		idx, err := strconv.Atoi(plRaw)
		if err != nil {
			return err
		}
		return applyOraclePlaylist(fake, idx, c.Param, value)
	}
	return applyOracleMixer(fake, session, c, value)
}

func applyOracleTransport(fake *dawtest.Fake, param string, value any) error {
	switch param {
	case "playing":
		if value == true {
			return fake.Play()
		}
		return fake.Stop()
	case "position":
		return fake.SetSongPosition(value.(float64))
	case "loop_mode":
		return fake.SetLoopMode(value.(string))
	case "tempo_bpm":
		return fake.SetTempo(value.(float64))
	case "recording":
		return fake.SetRecording(value.(bool))
	case "metronome":
		return fake.SetMetronome(value.(bool))
	case "precount":
		return fake.SetPrecount(value.(bool))
	default:
		return errOracle("unsupported transport param: " + param)
	}
}

func applyOracleChannel(fake *dawtest.Fake, session dawtest.Session, name, param string, value any) error {
	chID := 0
	for i, ch := range session.Channels {
		if ch.Name == name {
			chID = i + 1
			break
		}
	}
	if stepRaw, ok := strings.CutPrefix(param, "step:"); ok {
		step, err := strconv.Atoi(stepRaw)
		if err != nil {
			return err
		}
		return fake.SetChannelSteps(chID, 1, []daw.StepBit{{Step: step, On: value.(bool)}})
	}
	switch param {
	case "muted":
		return fake.SetChannelMute(chID, value.(bool))
	case "soloed":
		return fake.SetChannelSolo(chID, value.(bool))
	case "selected":
		return fake.SetChannelSelected(chID, value.(bool), false)
	case "volume":
		return fake.SetChannelVolume(chID, value.(float64))
	case "pan":
		return fake.SetChannelPan(chID, value.(float64))
	case "name":
		return fake.SetChannelName(chID, value.(string))
	case "color":
		return fake.SetChannelColor(chID, value.(string))
	default:
		return errOracle("unsupported channel param: " + param)
	}
}

func applyOraclePattern(fake *dawtest.Fake, idx int, param string, value any) error {
	switch param {
	case "name":
		return fake.RenamePattern(idx, value.(string))
	case "color":
		return fake.SetPatternColor(idx, value.(string))
	case "selected":
		return fake.SelectPattern(idx, value.(bool))
	case "active":
		if value == true {
			return fake.JumpToPattern(idx)
		}
		return nil
	default:
		return errOracle("unsupported pattern param: " + param)
	}
}

func applyOraclePlaylist(fake *dawtest.Fake, idx int, param string, value any) error {
	switch param {
	case "name":
		return fake.SetPlaylistTrackName(idx, value.(string))
	case "color":
		return fake.SetPlaylistTrackColor(idx, value.(string))
	case "muted":
		return fake.SetPlaylistTrackMute(idx, value.(bool))
	case "soloed":
		return fake.SetPlaylistTrackSolo(idx, value.(bool))
	case "selected":
		return fake.SetPlaylistTrackSelected(idx, value.(bool))
	default:
		return errOracle("unsupported playlist param: " + param)
	}
}

func applyOracleMixer(fake *dawtest.Fake, session dawtest.Session, c Change, value any) error {
	track := findSessionTrack(session, c.Track)
	if tail, ok := strings.CutPrefix(c.Param, "send:"); ok {
		return applyOracleSend(fake, session, track, tail, value.(float64))
	}
	if pluginName, ok := strings.CutPrefix(c.Param, "fx:"); ok && track > 0 {
		return applyOracleFX(fake, session, track, pluginName, value.(float64))
	}
	if eqSpec, ok := strings.CutPrefix(c.Param, "eq:"); ok {
		return applyOracleEQ(fake, track, eqSpec, value.(float64))
	}
	switch c.Param {
	case "polarity_reversed":
		return fake.SetTrackPolarity(track, value.(bool))
	case "slots_enabled":
		return fake.SetTrackSlotsEnabled(track, value.(bool))
	case "armed":
		return fake.SetTrackArmed(track, value.(bool))
	case "swap_channels":
		return fake.SetTrackSwapChannels(track, value.(bool))
	case "color":
		return fake.SetTrackColor(track, value.(string))
	default:
		return fake.SetParam(track, c.Param, value)
	}
}

func findSessionTrack(session dawtest.Session, name string) int {
	for i, tr := range session.Tracks {
		if tr.Name == name {
			return i + 1
		}
	}
	return 0
}

func applyOracleSend(fake *dawtest.Fake, session dawtest.Session, track int, tail string, val float64) error {
	if dest := findSessionTrack(session, tail); dest > 0 {
		return fake.SetTrackSendVolume(track, dest, val)
	}
	return nil
}

func applyOracleFX(fake *dawtest.Fake, session dawtest.Session, track int, pluginName string, val float64) error {
	for i, p := range session.Tracks[track-1].Plugins {
		for j, v := range p.Params {
			if p.Name+":"+v.Name == pluginName {
				if err := fake.SetFXParam(track, i+1, j+1, val); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func applyOracleEQ(fake *dawtest.Fake, track int, spec string, val float64) error {
	parts := strings.Split(spec, ":")
	if len(parts) != 2 {
		return errOracle("invalid eq param: " + spec)
	}
	band, err := strconv.Atoi(parts[0])
	if err != nil {
		return err
	}
	switch parts[1] {
	case "gain":
		return fake.SetMixerEQ(track, band, &val, nil, nil)
	case "frequency":
		return fake.SetMixerEQ(track, band, nil, &val, nil)
	case "bandwidth":
		return fake.SetMixerEQ(track, band, nil, nil, &val)
	default:
		return errOracle("invalid eq field: " + parts[1])
	}
}
