# ADR 0007: Undo Through the DAW, Not the Model

## Context

When a change in FL Studio is unwanted or slightly off, asking the LLM to "undo" or reverse its previous move is slow, error-prone, and incomplete: the model may misremember the prior value, issue a different parameter change, or fail while the user is waiting to recover their project state.

## Decision

Route undo directly to FL Studio's native undo history (`general.undo()`):

- `FLStudio.Undo()` sends `{"op": "undo"}` to `device_Tonelab.py`, which calls `general.undo()`.
- In the desktop app (`AgentService.Undo`) and CLI (`/undo`, `tonelab-cli undo`), undo bypasses the LLM orchestrator completely and invokes the DAW backend directly.
- When called by a model via the `undo` tool (`internal/agent/tools.go`), the tool returns `Reverted` with an explicit note stating that FL reversed its most recent change (which may belong to a manual user edit if one happened since) and advising `get_param` rather than assuming the resulting value.
- Over the shared local MCP bridge (`internal/mcplocal`), `undo` is marked `Effect: Reverts` (`DestructiveHint: true`, not idempotent) and is never automatically retried if a connection hiccups, because repeating an undo takes back a second action.

## Consequences

- Reverting a mistake takes one round trip (~1 ms over CoreMIDI SysEx) instead of an LLM completion.
- Undo semantics match FL Studio's own undo stack, with no duplicated state machine in Tonelab.
- Because `general.undo()` pops FL Studio's global undo stack, any manual edit made inside FL after Tonelab's command is popped first; the tool documentation and response note state this plainly.

## Evidence

- `internal/daw/flstudio/device_Tonelab.py`: `if op == "undo": general.undo()`.
- `internal/daw/flstudio.go`: `Undo()`.
- `internal/agent/tools.go`: `Reverted`, `undo()`, `Effect: Reverts`.
- `internal/app/README.md`: "`Undo` goes to the DAW directly."
- `internal/mcpserver/mcpserver.go`: `case agent.Reverts: annotations.DestructiveHint = ptr(true)`.
