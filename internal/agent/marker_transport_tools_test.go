package agent_test

import (
	"encoding/json"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/winterstim/tonelab/internal/agent"
	"github.com/winterstim/tonelab/internal/daw"
	"github.com/winterstim/tonelab/internal/daw/dawtest"
)

func TestMarkerAndPositionUndoAndNonUndoable(t *testing.T) {
	fake := dawtest.NewFake()
	tools := agent.NewTools(fake)
	sess := &agent.UndoSession{}
	ctx := sess.Context(t.Context())
	var grp agent.WriteGroup

	if res := tools.CallMCP(ctx, "transport", json.RawMessage(`{"action":"position","value":0.5}`)); res.Error != nil {
		t.Fatalf("position failed: %+v", res)
	}
	if res := tools.CallMCP(ctx, "transport", json.RawMessage(`{"action":"loop_mode","mode":"pattern"}`)); res.Error != nil {
		t.Fatalf("loop_mode failed: %+v", res)
	}
	st, err := fake.TransportState(time.Second)
	if err != nil || math.Abs(st.Position-0.5) > 1e-6 || st.LoopMode != daw.LoopPattern {
		t.Fatalf("unexpected transport: %+v, err=%v", st, err)
	}
	if res := tools.CallMCP(ctx, "undo", json.RawMessage(`{}`)); res.Error != nil {
		t.Fatalf("undo loop_mode: %+v", res)
	}
	st, err = fake.TransportState(time.Second)
	if err != nil || st.LoopMode != daw.LoopSong {
		t.Fatalf("expected song loop restored, got %+v, err=%v", st, err)
	}

	for _, tc := range []struct {
		tool string
		args string
	}{
		{"transport", `{"action":"playback_speed","speed":1.5}`},
	} {
		recorded := sess.Recorded(&grp, func() {
			r := tools.CallMCP(grp.Context(ctx), tc.tool, json.RawMessage(tc.args))
			if r.Error != nil {
				t.Fatalf("%s failed: %+v", tc.tool, r)
			}
		})
		if recorded {
			t.Fatalf("%s %s must not be recorded in undo journal", tc.tool, tc.args)
		}
	}
}

func TestTransportExtrasUndo(t *testing.T) {
	fake := dawtest.NewFake()
	tools := agent.NewTools(fake)
	ctx := t.Context()

	for _, args := range []string{
		`{"action":"tempo","bpm":135.5}`,
		`{"action":"recording","enabled":true}`,
		`{"action":"metronome","enabled":true}`,
		`{"action":"precount","enabled":true}`,
	} {
		if res := tools.CallMCP(ctx, "transport", json.RawMessage(args)); res.Error != nil {
			t.Fatalf("%s failed: %+v", args, res)
		}
	}
	st, err := fake.TransportState(time.Second)
	if err != nil || math.Abs(st.TempoBPM-135.5) > 1e-6 || !st.Recording || !st.Metronome || !st.Precount {
		t.Fatalf("unexpected transport extras: %+v, err=%v", st, err)
	}
	for range 4 {
		if res := tools.CallMCP(ctx, "undo", json.RawMessage(`{}`)); res.Error != nil {
			t.Fatalf("undo failed: %+v", res)
		}
	}
	st, err = fake.TransportState(time.Second)
	if err != nil || math.Abs(st.TempoBPM-120) > 1e-6 || st.Recording || st.Metronome || st.Precount {
		t.Fatalf("expected transport extras restored, got %+v, err=%v", st, err)
	}
}

func TestMarkerAddIsUndoableAndRefusesAnOccupiedPosition(t *testing.T) {
	t.Parallel()
	fake := dawtest.NewFake()
	tools := agent.NewTools(fake)
	ctx := (&agent.UndoSession{}).Context(t.Context())
	names := func() []string {
		t.Helper()
		markers, err := fake.Markers(time.Second)
		if err != nil {
			t.Fatal(err)
		}
		out := make([]string, 0, len(markers))
		for _, m := range markers {
			out = append(out, m.Name)
		}
		return out
	}
	before := names()
	if r := tools.CallMCP(ctx, "marker", json.RawMessage(`{"action":"add","name":"Chorus","bar":9}`)); r.Error != nil {
		t.Fatalf("add: %+v", r)
	}
	r := tools.CallMCP(ctx, "marker", json.RawMessage(`{"action":"add","name":"Drop","bar":9}`))
	if r.Error == nil || r.Error.Code != "marker_exists" {
		t.Fatalf("second marker on bar 9 must be refused, got %+v", r)
	}
	if got, want := names(), append(slices.Clone(before), "Chorus"); !slices.Equal(got, want) {
		t.Fatalf("markers %v, want %v", got, want)
	}
	if r := tools.CallMCP(ctx, "undo", json.RawMessage(`{}`)); r.Error != nil {
		t.Fatalf("undo: %+v", r)
	}
	if got := names(); !slices.Equal(got, before) {
		t.Fatalf("markers after undo %v, want %v", got, before)
	}
}
