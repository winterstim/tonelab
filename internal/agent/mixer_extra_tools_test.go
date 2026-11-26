package agent_test

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/winterstim/tonelab/internal/agent"
	"github.com/winterstim/tonelab/internal/daw/dawtest"
)

func TestMixerExtraToolsAndUndo(t *testing.T) {
	fake := dawtest.NewFake()
	tools := agent.NewTools(fake)
	ctx := t.Context()

	if res := tools.CallMCP(ctx, "mixer_extra", json.RawMessage(`{"action":"rename","track_id":1,"name":"Clean Guitar"}`)); res.Error != nil {
		t.Fatalf("rename failed: %+v", res)
	}
	if res := tools.CallMCP(ctx, "mixer_extra", json.RawMessage(`{"action":"eq","track_id":1,"band":2,"gain":0.7,"frequency":0.45}`)); res.Error != nil {
		t.Fatalf("eq failed: %+v", res)
	}
	eq, err := fake.MixerEQ(1, time.Second)
	if err != nil || math.Abs(eq[1].Gain-0.7) > 1e-6 || math.Abs(eq[1].Frequency-0.45) > 1e-6 {
		t.Fatalf("unexpected eq: %+v, err=%v", eq, err)
	}
	if undoRes := tools.CallMCP(ctx, "undo", json.RawMessage(`{}`)); undoRes.Error != nil {
		t.Fatalf("undo eq failed: %+v", undoRes)
	}
	eq, err = fake.MixerEQ(1, time.Second)
	if err != nil || math.Abs(eq[1].Gain-0.5) > 1e-6 {
		t.Fatalf("expected eq restored to 0.5, got %+v, err=%v", eq, err)
	}
	if undoRes := tools.CallMCP(ctx, "undo", json.RawMessage(`{}`)); undoRes.Error != nil {
		t.Fatalf("undo rename failed: %+v", undoRes)
	}
	info, err := fake.MixerTrackInfo(1, time.Second)
	if err != nil || info.Name != "Guitar" {
		t.Fatalf("expected Guitar restored, got %+v, err=%v", info, err)
	}
}
