package agent_test

import (
	"encoding/json"
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/winterstim/tonelab/internal/agent"
	"github.com/winterstim/tonelab/internal/agent/llmtest"
	"github.com/winterstim/tonelab/internal/daw/dawtest"
)

func TestToolsModeUsesMCPCatalogAndUnits(t *testing.T) {
	fake := dawtest.NewFake()
	tools := agent.NewTools(fake)
	call := func(name, args string) llmtest.Turn {
		return llmtest.Turn{ToolCalls: []llmtest.ToolCall{{ID: name, Name: name, Arguments: args}}}
	}
	server := llmtest.New(t, call("set_param", `{"track_id":1,"param_name":"volume","db":-6}`), llmtest.Turn{Content: "Done."}, call("play", "{}"), llmtest.Turn{Content: "Playing."}, call("stop", "{}"), llmtest.Turn{Content: "Stopped."})
	orch := agent.NewOrchestrator(agent.Config{BaseURL: server.BaseURL(), Model: "test"}, tools)
	for _, item := range []struct {
		prompt  string
		playing bool
	}{{"Set Guitar to -6 dB.", false}, {"Play.", true}, {"Stop.", false}} {
		response := orch.Send(item.prompt)
		if response.Error != nil || len(response.Steps) != 1 || response.Steps[0].Failed {
			t.Fatalf("failed turn: %+v", response)
		}
		state, err := fake.TransportState(time.Second)
		if err != nil || state.Playing != item.playing {
			t.Fatalf("transport: %+v, %v", state, err)
		}
	}
	db, err := fake.ReadVolumeDB(1, time.Second)
	if err != nil || math.Abs(db+6) > .01 {
		t.Fatalf("volume %v dB, %v", db, err)
	}
	got := server.Requests()[0].Tools
	want := tools.MCPDefinitions()
	if len(got) != len(want) {
		t.Fatalf("tools: %d, want %d", len(got), len(want))
	}
	for i, tool := range got {
		var a, b any
		if err := json.Unmarshal(tool.Function.Parameters, &a); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(want[i].InputSchemaJSON()), &b); err != nil {
			t.Fatal(err)
		}
		if tool.Function.Name != want[i].Name || !reflect.DeepEqual(a, b) {
			t.Fatalf("catalog differs at %s", want[i].Name)
		}
	}
}

func TestCodeModeCanUndoScript(t *testing.T) {
	fake := dawtest.NewFake()
	before := fake.Snapshot()
	server := llmtest.New(t,
		llmtest.Turn{ToolCalls: []llmtest.ToolCall{{ID: "script", Name: "run_script", Arguments: `{"script":"daw.setParam(1,'volume',0.31); daw.setParam(1,'pan',0.22);"}`}}},
		llmtest.Turn{Content: "Changed."},
		llmtest.Turn{ToolCalls: []llmtest.ToolCall{{ID: "undo", Name: "undo", Arguments: "{}"}}},
		llmtest.Turn{Content: "Restored."})
	orch := agent.NewOrchestrator(agent.Config{BaseURL: server.BaseURL(), Model: "test", Mode: agent.ModeCode}, agent.NewTools(fake))
	for _, prompt := range []string{"Change both controls.", "Undo that."} {
		r := orch.Send(prompt)
		if r.Error != nil || len(r.Steps) != 1 || r.Steps[0].Failed {
			t.Fatalf("failed turn: %+v", r)
		}
	}
	if !reflect.DeepEqual(before, fake.Snapshot()) {
		t.Fatal("undo did not restore the script group")
	}
}
