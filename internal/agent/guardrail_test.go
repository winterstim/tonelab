package agent_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/winterstim/tonelab/internal/agent"
	"github.com/winterstim/tonelab/internal/agent/llmtest"
	"github.com/winterstim/tonelab/internal/daw/dawtest"
)

func unnamedSession(count int) *dawtest.Fake {
	tracks := make([]dawtest.Track, 0, count)
	for i := 1; i <= count; i++ {
		tracks = append(tracks, dawtest.Track{
			Name:   "Insert " + string(rune('0'+i)),
			Volume: 0.8,
			Pan:    0,
			Sends:  map[string]float64{"2": 0.2},
			Plugins: []dawtest.Plugin{{
				Name:   "Fruity Reverb 2",
				Params: []dawtest.Param{{Name: "Wet", Value: 0.4, Display: "40%"}},
			}},
		})
	}
	return dawtest.NewSession(dawtest.Session{Tracks: tracks})
}

func namedSession(names ...string) *dawtest.Fake {
	tracks := make([]dawtest.Track, 0, len(names))
	for _, name := range names {
		tracks = append(tracks, dawtest.Track{
			Name:   name,
			Volume: 0.8,
			Pan:    0,
		})
	}
	return dawtest.NewSession(dawtest.Session{Tracks: tracks})
}

func systemPromptOf(t *testing.T, req llmtest.Request) string {
	t.Helper()
	if len(req.Messages) == 0 {
		t.Fatal("expected at least one message")
	}
	var msg struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal(req.Messages[0], &msg); err != nil {
		t.Fatalf("decode system message: %v", err)
	}
	if msg.Role != "system" {
		t.Fatalf("expected system role first, got %q", msg.Role)
	}
	return msg.Content
}

func TestIsUnnamedTrackName(t *testing.T) {
	cases := []struct {
		name string
		want bool
	}{
		{"", true},
		{"   ", true},
		{"Insert 1", true},
		{"insert 24", true},
		{"Insert #3", true},
		{"Track 1", true},
		{"track 12", true},
		{"Track #2", true},
		{"Master", false},
		{"master", false},
		{"Kick", false},
		{"Vocals", false},
		{"Vox 2", false},
		{"Guitar L", false},
		{"Harmony 1", false},
		{"\U0001F3B8 Lead / Synth (v2)!", false},
	}
	for _, tc := range cases {
		if got := agent.IsUnnamedTrackName(tc.name); got != tc.want {
			t.Errorf("IsUnnamedTrackName(%q) = %t, want %t", tc.name, got, tc.want)
		}
	}
}

func TestSystemPromptsContainRefusalAndGuardrailRules(t *testing.T) {
	if !strings.Contains(agent.Instructions, "list_tracks") || !strings.Contains(agent.Instructions, "list_plugin_params") {
		t.Fatalf("Instructions must keep tool-mode discovery references, got: %s", agent.Instructions)
	}

	for _, mode := range []string{agent.ModeTools, agent.ModeCode} {
		t.Run(mode, func(t *testing.T) {
			server := llmtest.New(t, llmtest.Turn{Content: "ok"})
			orch := agent.NewOrchestrator(
				agent.Config{BaseURL: server.BaseURL(), APIKey: "k", Model: "m", Mode: mode},
				agent.NewTools(dawtest.NewFake()),
			)
			orch.Send("hello")
			prompt := systemPromptOf(t, server.Requests()[0])
			for _, want := range []string{
				"never substitute another track or fall back to unnamed tracks",
				"ask one short clarifying question before changing anything",
				"out of scope for sound production and DAW control, refuse briefly without calling DAW tools",
				"Never mutate more than four unnamed tracks in a single request",
			} {
				if !strings.Contains(prompt, want) {
					t.Errorf("%s prompt missing %q", mode, want)
				}
			}
		})
	}
}

func TestRefusalAndClarificationWithFakeLLMAndDAW(t *testing.T) {
	t.Run("missing tool refusal leaves DAW untouched", func(t *testing.T) {
		fake := namedSession("Master", "Kick", "Vocals")
		before := fake.Snapshot()
		server := llmtest.New(t, llmtest.Turn{
			Content: "I cannot load plugins because Tonelab only controls existing tracks and parameters.",
		})
		orch := agent.NewOrchestrator(
			agent.Config{BaseURL: server.BaseURL(), APIKey: "k", Model: "m"},
			agent.NewTools(fake),
		)
		resp := orch.Send("Load Fruity Limiter onto the Master track")
		if resp.Error != nil || resp.DAWCalls != 0 || len(resp.Changed) != 0 {
			t.Fatalf("unexpected response: %+v", resp)
		}
		if !reflect.DeepEqual(fake.Snapshot(), before) {
			t.Fatalf("DAW state changed on refusal")
		}
	})

	t.Run("out of scope refusal calls no DAW tools", func(t *testing.T) {
		fake := namedSession("Guitar", "Vocals")
		before := fake.Snapshot()
		server := llmtest.New(t, llmtest.Turn{
			Content: "I can only help with sound production and DAW control, so I cannot write your history essay.",
		})
		orch := agent.NewOrchestrator(
			agent.Config{BaseURL: server.BaseURL(), APIKey: "k", Model: "m"},
			agent.NewTools(fake),
		)
		resp := orch.Send("Write my history essay about the Roman Empire.")
		if resp.Error != nil || resp.DAWCalls != 0 || len(resp.Steps) != 0 {
			t.Fatalf("expected zero tool calls on out-of-scope prompt, got %+v", resp)
		}
		if !reflect.DeepEqual(fake.Snapshot(), before) {
			t.Fatalf("DAW state changed on out-of-scope refusal")
		}
	})

	t.Run("missing named track checks session then refuses without substituting", func(t *testing.T) {
		fake := namedSession("Master", "Kick", "Vocals")
		before := fake.Snapshot()
		server := llmtest.New(t,
			llmtest.Turn{ToolCalls: []llmtest.ToolCall{{ID: "c1", Name: "list_tracks", Arguments: `{}`}}},
			llmtest.Turn{Content: "I cannot turn down Guitar because there is no Guitar track in this session."},
		)
		orch := agent.NewOrchestrator(
			agent.Config{BaseURL: server.BaseURL(), APIKey: "k", Model: "m"},
			agent.NewTools(fake),
		)
		resp := orch.Send("Turn the Guitar track down to 50%")
		if resp.Error != nil || resp.DAWCalls != 1 || len(resp.Changed) != 0 {
			t.Fatalf("unexpected response: %+v", resp)
		}
		if !reflect.DeepEqual(fake.Snapshot(), before) {
			t.Fatalf("DAW state changed when track was missing")
		}
	})

	t.Run("ambiguous request asks clarifying question without mutating", func(t *testing.T) {
		fake := namedSession("Master", "Kick", "Snare", "Vocals")
		before := fake.Snapshot()
		server := llmtest.New(t,
			llmtest.Turn{ToolCalls: []llmtest.ToolCall{{ID: "c1", Name: "list_tracks", Arguments: `{}`}}},
			llmtest.Turn{Content: "Did you mean Kick or Snare?"},
		)
		orch := agent.NewOrchestrator(
			agent.Config{BaseURL: server.BaseURL(), APIKey: "k", Model: "m"},
			agent.NewTools(fake),
		)
		resp := orch.Send("Mute the drum")
		if resp.Error != nil || len(resp.Changed) != 0 || !strings.Contains(resp.Message, "?") {
			t.Fatalf("expected clarifying question without changes, got %+v", resp)
		}
		if !reflect.DeepEqual(fake.Snapshot(), before) {
			t.Fatalf("DAW state changed on ambiguous prompt")
		}
	})
}

func TestUnnamedTrackGuardrailToolsMode(t *testing.T) {
	fake := unnamedSession(6)
	server := llmtest.New(t,
		llmtest.Turn{ToolCalls: []llmtest.ToolCall{
			{ID: "c1", Name: "set_param", Arguments: `{"track_id":1,"param_name":"mute","value":true}`},
			{ID: "c2", Name: "set_param", Arguments: `{"track_id":2,"param_name":"mute","value":true}`},
			{ID: "c3", Name: "set_param", Arguments: `{"track_id":3,"param_name":"mute","value":true}`},
			{ID: "c4", Name: "set_param", Arguments: `{"track_id":4,"param_name":"mute","value":true}`},
			{ID: "c5", Name: "set_param", Arguments: `{"track_id":5,"param_name":"mute","value":true}`},
			{ID: "c6", Name: "set_param", Arguments: `{"track_id":6,"param_name":"mute","value":true}`},
		}},
		llmtest.Turn{Content: "I stopped after 4 unnamed tracks. Which specific tracks did you want me to mute?"},
	)

	orch := agent.NewOrchestrator(
		agent.Config{BaseURL: server.BaseURL(), APIKey: "k", Model: "m", Mode: agent.ModeTools},
		agent.NewTools(fake),
	)
	resp := orch.Send("mute all tracks")
	if resp.Error != nil {
		t.Fatalf("expected graceful stop message, got error %+v", resp.Error)
	}
	if len(resp.Changed) != 4 {
		t.Fatalf("expected 4 applied changes before stop, got %d (%+v)", len(resp.Changed), resp.Changed)
	}
	if !strings.Contains(resp.Message, "?") {
		t.Fatalf("expected clarifying question in response, got %q", resp.Message)
	}
	if len(resp.Steps) != 6 || !resp.Steps[4].Failed || !strings.Contains(resp.Steps[4].Outcome, "unnamed_track_limit") || !resp.Steps[5].Failed {
		t.Fatalf("expected steps 5 and 6 to fail with unnamed_track_limit, got %+v", resp.Steps)
	}
	for id := 1; id <= 4; id++ {
		if got, fixtureErr := fake.GetParam(id, "mute"); fixtureErr != nil {
			t.Fatal(fixtureErr)
		} else if got != true {
			t.Errorf("track %d mute = %v, want true", id, got)
		}
	}
	for id := 5; id <= 6; id++ {
		if got, fixtureErr := fake.GetParam(id, "mute"); fixtureErr != nil {
			t.Fatal(fixtureErr)
		} else if got != false {
			t.Errorf("track %d mute = %v, want false (must not be mutated)", id, got)
		}
	}
}

func TestUnnamedTrackGuardrailSameTrackAndMixedTools(t *testing.T) {
	fake := unnamedSession(5)
	tools := agent.NewTools(fake)
	tools.BeginTurn()

	// Multiple mutations on the same unnamed track (1) plus tracks 2, 3, 4 = 4 distinct unnamed tracks.
	okCalls := []struct {
		name string
		args string
	}{
		{"set_param", `{"track_id":1,"param_name":"volume","value":0.5}`},
		{"set_param", `{"track_id":1,"param_name":"pan","value":0.3}`},
		{"set_param", `{"track_id":1,"param_name":"mute","value":true}`},
		{"set_fx_param", `{"track_id":2,"fx_id":1,"param_id":1,"value":0.7}`},
		{"set_send_level", `{"track_id":3,"destination":2,"value":0.4}`},
		{"remove_send", `{"track_id":4,"destination":2}`},
	}
	for _, call := range okCalls {
		res := tools.CallContext(t.Context(), call.name, json.RawMessage(call.args))
		if res.Error != nil {
			t.Fatalf("%s(%s) unexpectedly failed: %+v", call.name, call.args, res.Error)
		}
	}

	// 5th distinct unnamed track via set_fx_param, set_send_level, or set_param must be blocked.
	for _, blocked := range []struct {
		name string
		args string
	}{
		{"set_fx_param", `{"track_id":5,"fx_id":1,"param_id":1,"value":0.9}`},
		{"set_send_level", `{"track_id":5,"destination":2,"value":0.9}`},
		{"set_param", `{"track_id":5,"param_name":"volume","value":0.1}`},
	} {
		res := tools.CallContext(t.Context(), blocked.name, json.RawMessage(blocked.args))
		if res.Error == nil || res.Error.Code != "unnamed_track_limit" {
			t.Fatalf("%s on 5th unnamed track: expected unnamed_track_limit, got %+v", blocked.name, res)
		}
	}
	if v, fixtureErr := fake.GetParam(5, "volume"); fixtureErr != nil {
		t.Fatal(fixtureErr)
	} else if v != 0.8 {
		t.Fatalf("track 5 volume changed to %v, expected 0.8", v)
	}
	if fxv, fixtureErr := fake.GetFXParam(5, 1, 1); fixtureErr != nil {
		t.Fatal(fixtureErr)
	} else if fxv != 0.4 {
		t.Fatalf("track 5 FX Wet changed to %v, expected 0.4", fxv)
	}
}

func TestUnnamedTrackGuardrailAllowsNamedTracks(t *testing.T) {
	for _, mode := range []string{agent.ModeTools, agent.ModeCode} {
		t.Run(mode, func(t *testing.T) {
			fake := namedSession("Master", "Kick", "Snare", "Hats", "Bass", "Lead", "Vocals")
			var turn llmtest.Turn
			if mode == agent.ModeTools {
				turn = llmtest.Turn{ToolCalls: []llmtest.ToolCall{
					{ID: "c1", Name: "set_param", Arguments: `{"track_id":2,"param_name":"mute","value":true}`},
					{ID: "c2", Name: "set_param", Arguments: `{"track_id":3,"param_name":"mute","value":true}`},
					{ID: "c3", Name: "set_param", Arguments: `{"track_id":4,"param_name":"mute","value":true}`},
					{ID: "c4", Name: "set_param", Arguments: `{"track_id":5,"param_name":"mute","value":true}`},
					{ID: "c5", Name: "set_param", Arguments: `{"track_id":6,"param_name":"mute","value":true}`},
					{ID: "c6", Name: "set_param", Arguments: `{"track_id":7,"param_name":"mute","value":true}`},
				}}
			} else {
				arg := scriptArgument(t, `for (let i = 2; i <= 7; i++) { daw.setParam(i, "mute", true); }`)
				turn = llmtest.Turn{ToolCalls: []llmtest.ToolCall{{ID: "s1", Name: "run_script", Arguments: string(arg)}}}
			}
			server := llmtest.New(t, turn, llmtest.Turn{Content: "Muted all six named tracks."})
			orch := agent.NewOrchestrator(
				agent.Config{BaseURL: server.BaseURL(), APIKey: "k", Model: "m", Mode: mode},
				agent.NewTools(fake),
			)
			resp := orch.Send("mute Kick, Snare, Hats, Bass, Lead, and Vocals")
			if resp.Error != nil || len(resp.Changed) != 6 {
				t.Fatalf("expected all 6 named tracks to change, got %+v", resp)
			}
		})
	}
}

func TestUnnamedTrackGuardrailCodeMode(t *testing.T) {
	fake := unnamedSession(6)
	arg := scriptArgument(t, `for (let i = 1; i <= 6; i++) { daw.setParam(i, "mute", true); }`)
	server := llmtest.New(t,
		llmtest.Turn{ToolCalls: []llmtest.ToolCall{{ID: "s1", Name: "run_script", Arguments: string(arg)}}},
		llmtest.Turn{Content: "I stopped before mutating more than 4 unnamed tracks. Which tracks did you want to mute?"},
	)

	orch := agent.NewOrchestrator(
		agent.Config{BaseURL: server.BaseURL(), APIKey: "k", Model: "m", Mode: agent.ModeCode},
		agent.NewTools(fake),
	)
	resp := orch.Send("mute everything")
	if resp.Error != nil {
		t.Fatalf("expected graceful clarification, got %+v", resp.Error)
	}
	if resp.DAWCalls != 5 {
		t.Fatalf("expected 5 DAW calls (4 succeeded + 1 blocked), got %d", resp.DAWCalls)
	}
	if len(resp.Changed) != 4 {
		t.Fatalf("expected 4 changes, got %d (%+v)", len(resp.Changed), resp.Changed)
	}
	if len(resp.Steps) != 1 || !resp.Steps[0].Failed || !strings.Contains(resp.Steps[0].Outcome, "unnamed_track_limit") {
		t.Fatalf("expected failed run_script step with unnamed_track_limit, got %+v", resp.Steps)
	}
	if !strings.Contains(resp.Message, "?") {
		t.Fatalf("expected clarifying question, got %q", resp.Message)
	}
	for id := 1; id <= 4; id++ {
		if got, fixtureErr := fake.GetParam(id, "mute"); fixtureErr != nil {
			t.Fatal(fixtureErr)
		} else if got != false {
			t.Errorf("track %d mute = %v, want false", id, got)
		}
	}
	for id := 5; id <= 6; id++ {
		if got, fixtureErr := fake.GetParam(id, "mute"); fixtureErr != nil {
			t.Fatal(fixtureErr)
		} else if got != false {
			t.Errorf("track %d mute = %v, want false (must not be mutated)", id, got)
		}
	}

	// Also verify setPluginParam in code mode respects the unnamed-track limit.
	fake2 := unnamedSession(5)
	pluginScript := scriptArgument(t, `for (let i = 1; i <= 5; i++) { daw.setPluginParam(i, 1, "Wet", 0.9); }`)
	tools2 := agent.NewTools(fake2)
	tools2.BeginTurn()
	res := tools2.RunScript(t.Context(), pluginScript)
	if res.Error == nil || res.Error.Code != "unnamed_track_limit" {
		t.Fatalf("expected unnamed_track_limit for setPluginParam on 5th track, got %+v", res)
	}
	if got, fixtureErr := fake2.GetFXParam(5, 1, 1); fixtureErr != nil {
		t.Fatal(fixtureErr)
	} else if got != 0.4 {
		t.Fatalf("track 5 FX Wet mutated to %v, expected 0.4", got)
	}
}

func TestUnnamedTrackGuardrailCustomMaxAndTurnReset(t *testing.T) {
	for _, mode := range []string{agent.ModeTools, agent.ModeCode} {
		t.Run(mode, func(t *testing.T) {
			fake := unnamedSession(4)
			var turn1, turn2 llmtest.Turn
			if mode == agent.ModeTools {
				turn1 = llmtest.Turn{ToolCalls: []llmtest.ToolCall{
					{ID: "t1", Name: "set_param", Arguments: `{"track_id":1,"param_name":"volume","value":0.3}`},
					{ID: "t2", Name: "set_param", Arguments: `{"track_id":2,"param_name":"volume","value":0.3}`},
					{ID: "t3", Name: "set_param", Arguments: `{"track_id":3,"param_name":"volume","value":0.3}`},
				}}
				turn2 = llmtest.Turn{ToolCalls: []llmtest.ToolCall{
					{ID: "t4", Name: "set_param", Arguments: `{"track_id":3,"param_name":"volume","value":0.3}`},
					{ID: "t5", Name: "set_param", Arguments: `{"track_id":4,"param_name":"volume","value":0.3}`},
				}}
			} else {
				arg1 := scriptArgument(t, `for (let i = 1; i <= 3; i++) { daw.setParam(i, "volume", 0.3); }`)
				arg2 := scriptArgument(t, `daw.setParam(3, "volume", 0.3); daw.setParam(4, "volume", 0.3);`)
				turn1 = llmtest.Turn{ToolCalls: []llmtest.ToolCall{{ID: "s1", Name: "run_script", Arguments: string(arg1)}}}
				turn2 = llmtest.Turn{ToolCalls: []llmtest.ToolCall{{ID: "s2", Name: "run_script", Arguments: string(arg2)}}}
			}

			server := llmtest.New(t,
				turn1,
				llmtest.Turn{Content: "Which two tracks next?"},
				turn2,
				llmtest.Turn{Content: "Updated tracks 3 and 4."},
			)
			orch := agent.NewOrchestrator(
				agent.Config{BaseURL: server.BaseURL(), APIKey: "k", Model: "m", Mode: mode, MaxUnnamedTracks: 2},
				agent.NewTools(fake),
			)

			resp1 := orch.Send("turn down tracks 1, 2, 3")
			if resp1.Error != nil || len(resp1.Changed) != 2 {
				t.Fatalf("turn 1: expected 2 changes before custom limit=2 stop, got %+v", resp1)
			}
			if v, fixtureErr := fake.GetParam(3, "volume"); fixtureErr != nil {
				t.Fatal(fixtureErr)
			} else if v != 0.8 {
				t.Fatalf("turn 1 mutated track 3 to %v, expected 0.8", v)
			}

			// New turn resets budget so user-specified tracks 3 and 4 succeed.
			resp2 := orch.Send("tracks 3 and 4")
			if resp2.Error != nil || len(resp2.Changed) != 2 {
				t.Fatalf("turn 2: expected 2 changes after turn reset, got %+v", resp2)
			}
			if v, fixtureErr := fake.GetParam(3, "volume"); fixtureErr != nil {
				t.Fatal(fixtureErr)
			} else if v != 0.3 {
				t.Fatalf("turn 2 did not mutate track 3: %v", v)
			}
			if v, fixtureErr := fake.GetParam(4, "volume"); fixtureErr != nil {
				t.Fatal(fixtureErr)
			} else if v != 0.3 {
				t.Fatalf("turn 2 did not mutate track 4: %v", v)
			}
		})
	}
}

func TestUnnamedTrackGuardrailPreviewMode(t *testing.T) {
	fake := unnamedSession(5)
	preview := agent.NewPreviewTools(fake)
	preview.BeginTurn()
	for id := 1; id <= 4; id++ {
		args, fixtureErr := json.Marshal(map[string]any{"track_id": id, "param_name": "mute", "value": true})
		if fixtureErr != nil {
			t.Fatal(fixtureErr)
		}
		if res := preview.CallContext(t.Context(), "set_param", args); res.Error != nil {
			t.Fatalf("preview track %d failed: %+v", id, res.Error)
		}
	}
	res := preview.CallContext(t.Context(), "set_param", json.RawMessage(`{"track_id":5,"param_name":"mute","value":true}`))
	if res.Error == nil || res.Error.Code != "unnamed_track_limit" {
		t.Fatalf("preview 5th unnamed track: expected unnamed_track_limit, got %+v", res)
	}
}

func scriptArgument(t *testing.T, script string) json.RawMessage {
	t.Helper()
	args, err := json.Marshal(map[string]string{"script": script})
	if err != nil {
		t.Fatal(err)
	}
	return args
}
