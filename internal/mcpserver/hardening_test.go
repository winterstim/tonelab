package mcpserver_test

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/winterstim/tonelab/internal/agent"
	"github.com/winterstim/tonelab/internal/daw/dawtest"
	"github.com/winterstim/tonelab/internal/mcpserver"
)

func TestReadOnlyAndPage(t *testing.T) {
	fake := dawtest.NewFake()
	before := fake.Snapshot()
	client := connect(t, agent.NewTools(fake), mcpserver.Options{ReadOnly: true})
	ctx := t.Context()
	listed, err := client.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range listed.Tools {
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint || tool.OutputSchema == nil {
			t.Fatalf("unexpected schema or effect for %s", tool.Name)
		}
	}
	if out, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "set_param", Arguments: map[string]any{"track_id": 1, "param_name": "volume", "value": .1}}); err == nil && !out.IsError {
		t.Fatal("write accepted")
	}
	if !reflect.DeepEqual(before, fake.Snapshot()) {
		t.Fatal("read-only call changed state")
	}
	out, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "list_tracks", Arguments: map[string]any{"limit": 1}})
	if err != nil {
		t.Fatal(err)
	}
	data, fixtureErr := json.Marshal(out.StructuredContent)
	if fixtureErr != nil {
		t.Fatal(fixtureErr)
	}
	var page struct {
		Value struct {
			Items []any
			Next  int `json:"next_cursor"`
		}
	}
	if err = json.Unmarshal(data, &page); err != nil || len(page.Value.Items) != 1 || page.Value.Next != 1 {
		t.Fatalf("bad page: %s, %v", data, err)
	}
	for _, tool := range listed.Tools {
		if tool.Name == "list_plugin_params" {
			out, err := client.CallTool(ctx, &mcp.CallToolParams{Name: tool.Name, Arguments: map[string]any{"track_id": 1, "fx_id": 1, "limit": 1}})
			if err != nil || out.IsError || out.StructuredContent == nil {
				t.Fatalf("plugin page: %v, %v", out, err)
			}
		}
	}
}

func TestScriptCancellationRollsBack(t *testing.T) {
	fake := dawtest.NewFake()
	tools := agent.NewTools(fake)
	before := fake.Snapshot()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var steps int
	ctx = agent.WithScriptProgress(ctx, func(i int, _ string) { steps = i; cancel() })
	result := tools.RunScript(ctx, json.RawMessage(`{"script":"daw.setParam({track_id:1,param_name:'volume',value:0.23}); while(true){}"}`))
	if result.Error == nil || steps != 1 || !reflect.DeepEqual(before, fake.Snapshot()) {
		t.Fatalf("result: %+v, steps: %d", result, steps)
	}
}

func TestEveryToolProducesSchemaValidOutput(t *testing.T) {
	ctx := t.Context()
	client := connect(t, agent.NewTools(dawtest.NewFake()), mcpserver.Options{Status: func() mcpserver.Status { return mcpserver.Status{Connected: true} }})
	listed, err := client.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	arguments := map[string]map[string]any{
		"get_param":          {"track_id": 1, "param_name": "pan"},
		"set_param":          {"track_id": 1, "param_name": "pan", "value": .2},
		"list_fx":            {"track_id": 1},
		"list_plugin_params": {"track_id": 1, "fx_id": 1},
		"get_plugin_param":   {"track_id": 1, "fx_id": 1, "name": "Mix"},
		"set_plugin_param":   {"track_id": 1, "fx_id": 1, "name": "Mix", "value": .2},
		"get_send_level":     {"track_id": 1, "destination": 2},
		"set_send_level":     {"track_id": 1, "destination": 2, "value": .2},
		"remove_send":        {"track_id": 1, "destination": 2},
		"channel_read":       {"action": "list"},
		"channel":            {"action": "volume", "channel_id": 1, "value": .5},
		"pattern_read":       {"action": "list"},
		"pattern":            {"action": "rename", "pattern_id": 1, "name": "Intro"},
		"playlist_read":      {"action": "list"},
		"playlist_track":     {"action": "mute", "playlist_track_id": 1, "enabled": true},
		"marker_read":        {"action": "list"},
		"marker":             {"action": "jump", "delta": 1},
		"transport":          {"action": "position", "value": .25},
		"mixer_read":         {"action": "details", "track_id": 1},
		"mixer_extra":        {"action": "armed", "track_id": 1, "enabled": true},
		"plugin_info":        {"action": "presets", "track_id": 1, "fx_id": 1},
		"plugin_control":     {"action": "next_preset", "track_id": 1, "fx_id": 1},
		"window_read":        {"action": "state"},
		"window":             {"action": "show", "window": "piano_roll"},
		"run_script":         {"script": "daw.listTracks()"},
	}
	for _, tool := range listed.Tools {
		t.Run(tool.Name, func(t *testing.T) {
			data, fixtureErr := json.Marshal(tool.OutputSchema)
			if fixtureErr != nil {
				t.Fatal(fixtureErr)
			}
			var schema jsonschema.Schema
			if err := json.Unmarshal(data, &schema); err != nil || schema.Type != "object" {
				t.Fatalf("schema: %s, %v", data, err)
			}
			resolved, err := schema.Resolve(nil)
			if err != nil {
				t.Fatal(err)
			}
			args := arguments[tool.Name]
			if args == nil {
				args = map[string]any{}
			}
			result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: tool.Name, Arguments: args})
			if err != nil {
				t.Fatal(err)
			}
			if result.StructuredContent == nil {
				t.Fatal("missing structured output")
			}
			if err = resolved.Validate(result.StructuredContent); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestProtocolScriptProgress(t *testing.T) {
	ctx := t.Context()
	serverSide, clientSide := mcp.NewInMemoryTransports()
	server, err := mcpserver.New(agent.NewTools(dawtest.NewFake()), mcpserver.Options{}).Connect(ctx, serverSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := server.Close(); err != nil {
			t.Error(err)
		}
	}()
	notifications := make(chan float64, 2)
	cli := mcp.NewClient(&mcp.Implementation{Name: "progress"}, &mcp.ClientOptions{
		ProgressNotificationHandler: func(_ context.Context, r *mcp.ProgressNotificationClientRequest) {
			if r.Params.ProgressToken == "script-test" {
				notifications <- r.Params.Progress
			}
		},
	})
	session, err := cli.Connect(ctx, clientSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := session.Close(); err != nil {
			t.Error(err)
		}
	}()
	params := &mcp.CallToolParams{Name: "run_script", Arguments: map[string]any{"script": "daw.listTracks();daw.listTracks();"}}
	params.SetProgressToken("script-test")
	if result, err := session.CallTool(ctx, params); err != nil || result.IsError {
		t.Fatalf("script: %v, %v", result, err)
	}
	for _, want := range []float64{1, 2} {
		select {
		case got := <-notifications:
			if got != want {
				t.Fatalf("progress %v, want %v", got, want)
			}
		case <-time.After(time.Second):
			t.Fatal("missing progress")
		}
	}
}

func TestScriptToolFailureRollsBackEvenWhenCaught(t *testing.T) {
	fake := dawtest.NewFake()
	before := fake.Snapshot()
	result := agent.NewTools(fake).RunScript(t.Context(), json.RawMessage(`{"script":"daw.setParam({track_id:1,param_name:'volume',value:0.23}); try { daw.getParam({track_id:999,param_name:'pan'}); } catch(e) {}"}`))
	if result.Error == nil || !reflect.DeepEqual(before, fake.Snapshot()) {
		t.Fatalf("result: %+v", result)
	}
}
