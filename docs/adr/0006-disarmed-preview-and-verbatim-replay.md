# ADR 0006: Preview in a Disarmed Orchestrator and Replay Plans Verbatim

## Context

Users working on a live FL Studio project often want to inspect what an AI agent proposes before any fader or plugin knob moves. Two failure modes arise if preview is implemented naively:

1. A mutable `dryRun` flag toggled on a shared `Tools` instance creates a race condition if another command executes concurrently.
2. Summarizing a preview in prose and re-asking the model to execute it when the user clicks "Apply" is non-deterministic: even at `temperature 0`, a second completion can pick different tool calls or values than the ones the user approved.

## Decision

Run previews in a separate `Orchestrator` backed by `NewPreviewTools(client)` (`dryRun: true` fixed at construction), and replay the resulting `PlannedCall` slice verbatim on apply:

- In `NewPreviewTools`, read-only tools (`list_tracks`, `get_param`, `list_fx`, `find_params`, `get_fx_param`) still query FL Studio so the model builds an accurate plan against real project state.
- Changing tools (`set_param`, `set_fx_param`, `undo`) return `Planned{Description: ...}` without writing to FL Studio.
- `Orchestrator.SendContext` captures each `PlannedCall{Tool, Arguments, Description}` in `Response.Plan`.
- `Orchestrator.Apply(plan)` executes `o.tools.Call(call.Tool, json.RawMessage(call.Arguments))` directly in sequence without invoking the LLM again, stopping on the first failure.

## Consequences

- Zero possibility of a preview turn mutating FL Studio state.
- What the user reviews in the preview is guaranteed to be the exact sequence of tool calls and arguments executed on apply.
- No extra LLM round trip or token spend when applying an approved plan.

## Evidence

- `internal/agent/tools.go`: `NewPreviewTools`, `Planned`, `dryRun`.
- `internal/agent/orchestrator.go`: `PlannedCall`, `Orchestrator.Apply`.
- `internal/app/agentservice.go`: `planner` interface (`Preview`, `Apply`).
- `internal/agent/README.md`: "Preview runs a separate orchestrator with the changing tools disarmed and keeps the plan executable, so `Apply` replays what the user saw rather than asking the model again."
