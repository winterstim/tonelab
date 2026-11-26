package agent_test

import (
	"encoding/json"
	"testing"

	"github.com/winterstim/tonelab/internal/agent"
	"github.com/winterstim/tonelab/internal/daw/dawtest"
)

func TestWindowToolsNonUndoable(t *testing.T) {
	fake := dawtest.NewFake()
	tools := agent.NewTools(fake)
	sess := &agent.UndoSession{}
	ctx := sess.Context(t.Context())
	var grp agent.WriteGroup

	state := tools.CallMCP(ctx, "window_read", json.RawMessage(`{"action":"state"}`))
	if state.Error != nil {
		t.Fatalf("window_read failed: %+v", state)
	}
	for _, args := range []string{
		`{"action":"show","window":"piano_roll"}`,
		`{"action":"focus","window":"playlist"}`,
		`{"action":"hide","window":"browser"}`,
		`{"action":"hint","message":"Checking mix"}`,
	} {
		recorded := sess.Recorded(&grp, func() {
			r := tools.CallMCP(grp.Context(ctx), "window", json.RawMessage(args))
			if r.Error != nil {
				t.Fatalf("%s failed: %+v", args, r)
			}
		})
		if recorded {
			t.Fatalf("%s must not record undo entry", args)
		}
	}
}
