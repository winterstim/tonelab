package main

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/winterstim/tonelab/internal/agent"
	"github.com/winterstim/tonelab/internal/agent/llmtest"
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

func TestEvalToolsVsCodeWithFakeLLMAndFakeDAW(t *testing.T) {
	const root = "../../eval"
	all, err := loadScenarios(root, "multi_step", false)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]scenario{}
	for _, s := range all {
		byID[s.ID] = s
	}
	// Pick two multi-step scenarios: one send+plugin FX, one mixer+plugin FX.
	s1 := byID["multi_step-006"] // send vocals to lead at 20% and set the lead reverb wet to 60%
	s2 := byID["multi_step-005"] // drop the bass to 60% and boost band 1 level on its EQ to 75%
	if s1.ID == "" || s2.ID == "" {
		t.Fatal("missing multi_step scenarios in eval fixtures")
	}

	// Scripted LLM turns for tools mode (multiple LLM round trips per scenario).
	toolsServer := llmtest.New(t,
		// Scenario 1 in tools mode: list_tracks -> find_params -> 2 writes -> final answer (4 LLM calls).
		llmtest.Turn{
			Usage:     map[string]any{"prompt_tokens": 500, "completion_tokens": 20},
			ToolCalls: []llmtest.ToolCall{{ID: "t1", Name: "list_tracks", Arguments: `{}`}},
		},
		llmtest.Turn{
			Usage:     map[string]any{"prompt_tokens": 700, "completion_tokens": 25},
			ToolCalls: []llmtest.ToolCall{{ID: "t2", Name: "find_params", Arguments: `{"track_id":6,"query":"Reverb Wet"}`}},
		},
		llmtest.Turn{
			Usage: map[string]any{"prompt_tokens": 900, "completion_tokens": 45},
			ToolCalls: []llmtest.ToolCall{
				{ID: "t3", Name: "set_send_level", Arguments: `{"track_id":8,"destination":6,"value":0.2}`},
				{ID: "t4", Name: "set_fx_param", Arguments: `{"track_id":6,"fx_id":1,"param_id":3,"value":0.6}`},
			},
		},
		llmtest.Turn{
			Usage:   map[string]any{"prompt_tokens": 1000, "completion_tokens": 15},
			Content: "Sent vocals to lead at 20% and set lead reverb wet to 60%.",
		},
		// Scenario 2 in tools mode: list_tracks -> find_params -> 2 writes -> final answer (4 LLM calls).
		llmtest.Turn{
			Usage:     map[string]any{"prompt_tokens": 500, "completion_tokens": 20},
			ToolCalls: []llmtest.ToolCall{{ID: "t5", Name: "list_tracks", Arguments: `{}`}},
		},
		llmtest.Turn{
			Usage:     map[string]any{"prompt_tokens": 700, "completion_tokens": 25},
			ToolCalls: []llmtest.ToolCall{{ID: "t6", Name: "find_params", Arguments: `{"track_id":5,"query":"Band 1 level"}`}},
		},
		llmtest.Turn{
			Usage: map[string]any{"prompt_tokens": 900, "completion_tokens": 45},
			ToolCalls: []llmtest.ToolCall{
				{ID: "t7", Name: "set_param", Arguments: `{"track_id":5,"param_name":"volume","value":0.6}`},
				{ID: "t8", Name: "set_fx_param", Arguments: `{"track_id":5,"fx_id":1,"param_id":2,"value":0.75}`},
			},
		},
		llmtest.Turn{
			Usage:   map[string]any{"prompt_tokens": 1000, "completion_tokens": 15},
			Content: "Dropped bass to 60% and set Band 1 level to 75%.",
		},
	)

	// Scripted LLM turns for code mode (2 LLM calls per scenario: 1 run_script + 1 answer).
	codeScript1 := `
		const tracks = daw.listTracks();
		const id = n => tracks.find(t => t.name === n).number;
		const vocals = id("Vocals");
		const lead = id("Lead");
		daw.listFx(lead);
		daw.setSendLevel(vocals, lead, 0.2);
		daw.setPluginParam(lead, 1, "Wet", 0.6);
	`
	codeScript2 := `
		const tracks = daw.listTracks();
		const bass = tracks.find(t => t.name === "Bass").number;
		daw.listFx(bass);
		daw.setParam(bass, "volume", 0.6);
		daw.setPluginParam(bass, 1, "Band 1 level", 0.75);
	`
	arg1, _ := json.Marshal(map[string]string{"script": codeScript1})
	arg2, _ := json.Marshal(map[string]string{"script": codeScript2})

	codeServer := llmtest.New(t,
		llmtest.Turn{
			Usage:     map[string]any{"prompt_tokens": 450, "completion_tokens": 50},
			ToolCalls: []llmtest.ToolCall{{ID: "c1", Name: "run_script", Arguments: string(arg1)}},
		},
		llmtest.Turn{
			Usage:   map[string]any{"prompt_tokens": 550, "completion_tokens": 15},
			Content: "Bass is at 25% and hats are panned left.",
		},
		llmtest.Turn{
			Usage:     map[string]any{"prompt_tokens": 450, "completion_tokens": 60},
			ToolCalls: []llmtest.ToolCall{{ID: "c2", Name: "run_script", Arguments: string(arg2)}},
		},
		llmtest.Turn{
			Usage:   map[string]any{"prompt_tokens": 600, "completion_tokens": 15},
			Content: "Dropped bass to 60% and set Band 1 level to 75%.",
		},
	)

	rate := rates{Input: 0.10, Cached: 0.025, Output: 0.40}
	scenarios := []scenario{s1, s2}

	// Capture final DAW snapshots separately too to verify identical DAW end-states.
	var toolsResults, codeResults []result
	for _, s := range scenarios {
		fTools, err := loadSession(root, s.Session)
		if err != nil {
			t.Fatal(err)
		}
		fCode, err := loadSession(root, s.Session)
		if err != nil {
			t.Fatal(err)
		}
		rTools := runFake(s, fTools, "test-model", toolsServer.BaseURL(), "k", "on", agent.ModeTools, rate)
		rCode := runFake(s, fCode, "test-model", codeServer.BaseURL(), "k", "on", agent.ModeCode, rate)
		if !rTools.Success {
			t.Fatalf("%s tools mode failed: %+v", s.ID, rTools.Reasons)
		}
		if !rCode.Success {
			t.Fatalf("%s code mode failed: %+v", s.ID, rCode.Reasons)
		}
		if !reflect.DeepEqual(fTools.Snapshot(), fCode.Snapshot()) {
			t.Fatalf("%s final DAW state mismatch:\ntools: %+v\ncode:  %+v", s.ID, fTools.Snapshot(), fCode.Snapshot())
		}
		toolsResults = append(toolsResults, rTools)
		codeResults = append(codeResults, rCode)
	}

	toolsRep := report{Mode: agent.ModeTools, Results: toolsResults, Total: aggregate(toolsResults)}
	codeRep := report{Mode: agent.ModeCode, Results: codeResults, Total: aggregate(codeResults)}

	if toolsRep.Total.Success != 1 || codeRep.Total.Success != 1 {
		t.Fatalf("expected 100%% success in both modes, got tools=%.2f code=%.2f", toolsRep.Total.Success, codeRep.Total.Success)
	}
	if codeRep.Total.Tokens.Calls >= toolsRep.Total.Tokens.Calls {
		t.Fatalf("expected fewer LLM calls in code mode: code=%d tools=%d", codeRep.Total.Tokens.Calls, toolsRep.Total.Tokens.Calls)
	}
	if toolsRep.Total.DAWCalls != 8 {
		t.Fatalf("expected 8 DAWCalls in tools mode, got %d", toolsRep.Total.DAWCalls)
	}
	if codeRep.Total.DAWCalls != 8 {
		t.Fatalf("expected 8 DAWCalls in code mode, got %d", codeRep.Total.DAWCalls)
	}

	// Verify daw_calls JSON serialization.
	encoded, err := json.Marshal(codeRep)
	if err != nil || !strings.Contains(string(encoded), `"daw_calls":8`) {
		t.Fatalf("expected daw_calls in JSON report, got %s (err=%v)", encoded, err)
	}

	cmp := compareTable(toolsRep, codeRep)
	for _, want := range []string{"tools", "code", "Success", "DAW calls", "LLM calls", "Tokens", "Latency p50/p95 ms", "Cost USD"} {
		if !strings.Contains(cmp, want) {
			t.Errorf("compareTable missing %q:\n%s", want, cmp)
		}
	}
}
