package evalcore

import (
	"bufio"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/winterstim/tonelab/internal/agent"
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
		if _, boolean := old.(bool); boolean {
			if _, ok := value.(bool); !ok {
				t.Errorf("%s: expected boolean", key)
				continue
			}
		} else if n, ok := value.(float64); !ok || math.IsNaN(n) || n < 0 || n > 1 {
			t.Errorf("%s: expected normalized number", key)
			continue
		}
		track := 0
		for i, tr := range session.Tracks {
			if tr.Name == c.Track {
				track = i + 1
				break
			}
		}
		tail, send := strings.CutPrefix(c.Param, "send:")
		pluginName, plugin := strings.CutPrefix(c.Param, "fx:")
		switch {
		case c.Param == "playing" && c.Track == "Transport":
			if value == true {
				err = fake.Play()
			} else {
				err = fake.Stop()
			}
		case send:
			for i, tr := range session.Tracks {
				if tr.Name == tail {
					err = fake.SetTrackSendVolume(track, i+1, value.(float64))
					break
				}
			}
		case plugin && track > 0:
			for i, p := range session.Tracks[track-1].Plugins {
				for j, v := range p.Params {
					if p.Name+":"+v.Name == pluginName {
						err = fake.SetFXParam(track, i+1, j+1, value.(float64))
					}
				}
			}
		default:
			err = fake.SetParam(track, c.Param, value)
		}
		if err != nil {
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
