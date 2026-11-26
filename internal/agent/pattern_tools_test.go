package agent_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/winterstim/tonelab/internal/agent"
	"github.com/winterstim/tonelab/internal/daw/dawtest"
)

func TestPatternToolsUndoable(t *testing.T) {
	fake := dawtest.NewFake()
	tools := agent.NewTools(fake)
	sess := &agent.UndoSession{}
	ctx := sess.Context(t.Context())

	if res := tools.CallMCP(ctx, "pattern", json.RawMessage(`{"action":"rename","pattern_id":1,"name":"Drop"}`)); res.Error != nil {
		t.Fatalf("rename failed: %+v", res)
	}
	if res := tools.CallMCP(ctx, "pattern", json.RawMessage(`{"action":"jump","pattern_id":2}`)); res.Error != nil {
		t.Fatalf("jump failed: %+v", res)
	}
	p2, err := fake.Pattern(2, time.Second)
	if err != nil || !p2.Active {
		t.Fatalf("expected pattern 2 active, got %+v, err=%v", p2, err)
	}
	if undoRes := tools.CallMCP(ctx, "undo", json.RawMessage(`{}`)); undoRes.Error != nil {
		t.Fatalf("undo jump failed: %+v", undoRes)
	}
	p1, err := fake.Pattern(1, time.Second)
	if err != nil || !p1.Active {
		t.Fatalf("expected pattern 1 active after undo, got %+v, err=%v", p1, err)
	}
	if undoRes := tools.CallMCP(ctx, "undo", json.RawMessage(`{}`)); undoRes.Error != nil {
		t.Fatalf("undo rename failed: %+v", undoRes)
	}
	p1, err = fake.Pattern(1, time.Second)
	if err != nil || p1.Name != "Pattern 1" {
		t.Fatalf("expected Pattern 1 name restored, got %+v, err=%v", p1, err)
	}
}

func TestPatternToolsNonUndoable(t *testing.T) {
	fake := dawtest.NewFake()
	tools := agent.NewTools(fake)
	sess := &agent.UndoSession{}
	ctx := sess.Context(t.Context())
	var grp agent.WriteGroup
	for _, args := range []string{
		`{"action":"create","name":"Outro"}`,
		`{"action":"clone","pattern_id":1}`,
	} {
		recorded := sess.Recorded(&grp, func() {
			r := tools.CallMCP(grp.Context(ctx), "pattern", json.RawMessage(args))
			if r.Error != nil {
				t.Fatalf("%s failed: %+v", args, r)
			}
		})
		if recorded {
			t.Fatalf("%s must not be recorded in undo journal", args)
		}
	}
}
