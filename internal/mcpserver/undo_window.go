package mcpserver

import (
	"context"
	"encoding/json"
	"time"

	"github.com/winterstim/tonelab/internal/agent"
)

// A host sends one request as a burst of writes. A person usually takes
// longer than this between requests.
const undoWindow = 10 * time.Second

// UndoWindow groups writes from one MCP session. Its caller serializes calls.
type UndoWindow struct {
	Journal *agent.UndoSession
	group   *agent.WriteGroup
	last    time.Time
}

// Call dispatches the tool within the current per-session undo window.
func (w *UndoWindow) Call(ctx context.Context, now time.Time, scriptID, name string, args json.RawMessage, invoke func(context.Context, string, json.RawMessage) agent.Result) (result agent.Result) {
	ctx = w.Journal.Context(ctx)
	if scriptID != "" {
		ctx = agent.ScriptWrites(ctx, scriptID)
	}
	// Every tool goes through the window: reads record nothing, so only
	// calls that actually write join or start a group.
	switch {
	case name == "undo" || name == "run_script":
		w.group = nil
		return invoke(ctx, name, args)
	case scriptID != "":
		w.group = nil
		return invoke(ctx, name, args)
	}
	group := w.group
	if group == nil || now.Sub(w.last) >= undoWindow {
		group = new(agent.WriteGroup)
	}
	if w.Journal.Recorded(group, func() { result = invoke(group.Context(ctx), name, args) }) {
		w.group, w.last = group, now
	}
	return result
}
