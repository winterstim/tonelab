package agent_test

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/winterstim/tonelab/internal/agent"
	"github.com/winterstim/tonelab/internal/daw/dawtest"
)

func TestChannelToolsUndoUnitsAndBatchSteps(t *testing.T) {
	fake := dawtest.NewFake()
	tools := agent.NewTools(fake)
	ctx := t.Context()

	res := tools.CallMCP(ctx, "channel_read", json.RawMessage(`{"action":"list"}`))
	if res.Error != nil || res.UntrustedData == "" {
		t.Fatalf("list failed: %+v", res)
	}

	res = tools.CallMCP(ctx, "channel", json.RawMessage(`{"action":"pan","channel_id":1,"percent":50}`))
	if res.Error != nil {
		t.Fatalf("pan failed: %+v", res)
	}
	ch, err := fake.Channel(1, time.Second)
	if err != nil || math.Abs(ch.Pan-0.75) > 1e-6 {
		t.Fatalf("expected pan 0.75, got %+v, err=%v", ch, err)
	}

	res = tools.CallMCP(ctx, "channel", json.RawMessage(`{"action":"steps","channel_id":1,"steps":[{"step":1,"on":true},{"step":5,"on":true}]}`))
	if res.Error != nil {
		t.Fatalf("steps failed: %+v", res)
	}
	grid, err := fake.ChannelSteps(1, 1, 8, time.Second)
	if err != nil || !grid.Steps[0].On || !grid.Steps[4].On {
		t.Fatalf("unexpected step grid after write: %+v, err=%v", grid, err)
	}

	if undoRes := tools.CallMCP(ctx, "undo", json.RawMessage(`{}`)); undoRes.Error != nil {
		t.Fatalf("undo steps failed: %+v", undoRes)
	}
	grid, err = fake.ChannelSteps(1, 1, 8, time.Second)
	if err != nil || grid.Steps[0].On || grid.Steps[4].On {
		t.Fatalf("expected steps restored after undo, got %+v, err=%v", grid.Steps, err)
	}
	if undoRes := tools.CallMCP(ctx, "undo", json.RawMessage(`{}`)); undoRes.Error != nil {
		t.Fatalf("undo pan failed: %+v", undoRes)
	}
	ch, err = fake.Channel(1, time.Second)
	if err != nil || math.Abs(ch.Pan-0.5) > 1e-6 {
		t.Fatalf("expected pan restored to 0.5, got %v, err=%v", ch.Pan, err)
	}
}

func TestChannelNonUndoableActionsOmitJournal(t *testing.T) {
	fake := dawtest.NewFake()
	tools := agent.NewTools(fake)
	sess := &agent.UndoSession{}
	ctx := sess.Context(t.Context())
	var grp agent.WriteGroup

	for _, args := range []string{
		`{"action":"quick_quantize","channel_id":1}`,
		`{"action":"editor","channel_id":1,"visible":true}`,
	} {
		recorded := sess.Recorded(&grp, func() {
			res := tools.CallMCP(grp.Context(ctx), "channel", json.RawMessage(args))
			if res.Error != nil {
				t.Fatalf("%s failed: %+v", args, res)
			}
		})
		if recorded {
			t.Fatalf("%s should not be recorded in undo journal", args)
		}
	}
}

func TestUnnamedChannelGuardrail(t *testing.T) {
	channels := make([]dawtest.Channel, 6)
	for i := range channels {
		channels[i] = dawtest.Channel{Name: "Channel " + string(rune('1'+i)), Volume: 0.78125}
	}
	fake := dawtest.NewSession(dawtest.Session{
		Tracks:   []dawtest.Track{{Name: "Master", Volume: 0.8}},
		Channels: channels,
	})
	tools := agent.NewTools(fake)
	ctx := t.Context()

	for i := 1; i <= 4; i++ {
		res := tools.CallMCP(ctx, "channel", json.RawMessage(`{"action":"mute","channel_id":`+string(rune('0'+i))+`,"enabled":true}`))
		if res.Error != nil {
			t.Fatalf("channel %d failed: %+v", i, res)
		}
	}
	res := tools.CallMCP(ctx, "channel", json.RawMessage(`{"action":"mute","channel_id":5,"enabled":true}`))
	if res.Error == nil || res.Error.Code != "unnamed_channel_limit" {
		t.Fatalf("expected unnamed_channel_limit on 5th unnamed channel, got %+v", res)
	}
	if !agent.IsUnnamedChannelName("Sampler") || agent.IsUnnamedChannelName("Kick") || !strings.Contains(res.Error.Message, "channels") {
		t.Fatalf("unexpected unnamed channel check or message: %v", res.Error)
	}
}
