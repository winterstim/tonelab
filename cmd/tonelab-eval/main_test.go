package main

import (
	"github.com/winterstim/tonelab/internal/agent"
	"path/filepath"
	"testing"
)

func TestScoreTranscript(t *testing.T) {
	s := scenario{ID: "one", Category: "test", Expect: expectation{Changes: []change{{Track: "1", Param: "volume", Value: 0.7}}, NoOther: true, Needed: []string{"get_param", "set_param"}}}
	o := observation{Initial: map[string]any{"1/volume": 0.5, "2/mute": false}, Final: map[string]any{"1/volume": 0.7, "2/mute": false}, Responses: []agent.Response{{Steps: []agent.Step{{Tool: "get_param"}, {Tool: "set_param"}, {Tool: "set_param", Failed: true}}, Changed: []agent.Change{{Confirmed: 0.7}}}}}
	r := score(s, o)
	if !r.Success || r.Calls != 3 || r.Needed != 2 || r.Confirmed != 1 {
		t.Fatalf("unexpected score: %+v", r)
	}
	o.Final["2/mute"] = true
	r = score(s, o)
	if r.Success {
		t.Fatal("unexpected change passed")
	}
}
func TestApproxAndResponses(t *testing.T) {
	v := 0.5
	s := scenario{Expect: expectation{Changes: []change{{Track: "1", Param: "volume", Approx: &v, Tol: .01}}, Clarify: true}}
	o := observation{Final: map[string]any{"1/volume": 0.505}, Responses: []agent.Response{{Message: "Which track?"}}}
	if !score(s, o).Success {
		t.Fatal("expected success")
	}
	o.Final["1/volume"] = 0.6
	if score(s, o).Success {
		t.Fatal("out of tolerance")
	}
	o.Responses[0].Error = &agent.Error{Code: "failure"}
	if score(s, o).Success {
		t.Fatal("error passed")
	}
}
func TestAggregate(t *testing.T) {
	m := aggregate([]result{{Success: true, Calls: 2, Needed: 1, LatencyMS: 10}, {LatencyMS: 20}})
	if m.Success != .5 || *m.Precision != .5 || m.P50 != 10 || m.P95 != 20 || m.Confirmed != nil {
		t.Fatalf("bad metrics: %+v", m)
	}
}

func TestEvaluationFixtures(t *testing.T) {
	const root = "../../eval"
	files, err := filepath.Glob(filepath.Join(root, "sessions", "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("session files: %v", err)
	}
	for _, file := range files {
		if _, err := loadSession(root, filepath.Base(file)); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
	}
	scenarios, err := loadScenarios(root, "", false)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range scenarios {
		f, err := loadSession(root, s.Session)
		if err != nil {
			t.Fatalf("%s: %v", s.ID, err)
		}
		state := f.Snapshot()
		for _, c := range s.Expect.Changes {
			if _, ok := state[key(c)]; !ok {
				t.Errorf("%s: unknown control %s", s.ID, key(c))
			}
		}
	}
}
