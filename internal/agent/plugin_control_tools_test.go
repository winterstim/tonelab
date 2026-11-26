package agent_test

import (
	"encoding/json"
	"testing"

	"github.com/winterstim/tonelab/internal/agent"
	"github.com/winterstim/tonelab/internal/daw/dawtest"
)

func TestPluginControlNonUndoableAndWindowLimits(t *testing.T) {
	fake := dawtest.NewFake()
	tools := agent.NewTools(fake)
	sess := &agent.UndoSession{}
	ctx := sess.Context(t.Context())
	var grp agent.WriteGroup

	info := tools.CallMCP(ctx, "plugin_info", json.RawMessage(`{"action":"presets","track_id":1,"fx_id":1}`))
	if info.Error != nil {
		t.Fatalf("plugin_info failed: %+v", info)
	}
	for _, args := range []string{
		`{"action":"next_preset","track_id":1,"fx_id":1}`,
		`{"action":"prev_preset","track_id":1,"fx_id":1}`,
		`{"action":"show_window","track_id":1,"fx_id":1}`,
		`{"action":"hide_window","channel_id":1}`,
	} {
		recorded := sess.Recorded(&grp, func() {
			r := tools.CallMCP(grp.Context(ctx), "plugin_control", json.RawMessage(args))
			if r.Error != nil {
				t.Fatalf("%s failed: %+v", args, r)
			}
		})
		if recorded {
			t.Fatalf("%s must not record undo entry", args)
		}
	}
	hideFX := tools.CallMCP(ctx, "plugin_control", json.RawMessage(`{"action":"hide_window","track_id":1,"fx_id":1}`))
	if hideFX.Error == nil {
		t.Fatal("expected error hiding mixer FX plugin window")
	}
}
