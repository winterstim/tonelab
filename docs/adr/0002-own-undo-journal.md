# ADR 0002: Reverse-order undo journal for Tonelab

## Context

Originally, Tonelab routed `undo` directly to FL Studio's global undo API: first `general.undo()`, then `general.undoUp()` because `general.undo()` toggles undo and redo on consecutive calls. During a live FL Studio 2026 audit on 25 Nov, three sequential mixer changes on Insert 1 (`pan`, `volume`, `mute`) followed by three `undo` calls reverted `volume` first, reverted `pan` twice, and never reverted `mute`.

FL Studio's internal undo stack coalesces or drops mixer and plugin state transitions unpredictably and interleaves any manual clicks inside FL Studio's UI with Tonelab's edits. Relying on FL's global stack, or asking the LLM to guess prior values, causes lost or out-of-order reversals.

## Decision

Tonelab maintains its own reverse-order undo journal (`internal/agent/journal.go`) for Tonelab-driven writes.

Before every mixer (`setParam`), send (`sendLevel`), or plugin (`WriteFX`) write, Tonelab reads the current value and, for sends, the active routing state. If the state changes, it appends an `undoEntry{Track, Param, Value, restore}` closure to the active `undoGroup` inside `undoJournal`, capped at 100 groups.

`GroupWrites(ctx)` groups all writes within one orchestrator turn (`SendContext`), one applied preview plan (`Apply`), or one Code Mode `RunScript` execution into a single undo group. Over MCP, `mcpserver` isolates journals per client connection via `UndoSession` (`s.journals` keyed by `request.Session`) and groups consecutive host calls sharing `_meta["tonelab/script-id"]` via `ScriptWrites`.

Calling the `undo` tool runs `Tools.undo` and `undoRecorded`, which pops the latest group and executes each entry's `restore` closure in reverse order. It confirms every restoration via read-back (`ConfirmParam`, `ReadSendState`, `ConfirmFXParam`) and returns `{restored, confirmed}`. On `*daw.FLStudio` and inside an MCP `UndoSession`, if the journal is empty, `Tools.undo` returns `nothing_to_undo` and leaves FL Studio's global undo stack untouched.

## Consequences

- Multi-step changes across mixer faders, sends, routing activation, and plugin parameters revert deterministically in exact reverse order with read-back confirmation.
- Manual user edits inside FL Studio are never accidentally popped by an agent or MCP `undo` call.
- Standalone direct-button `AgentService.Undo()` in the desktop app (`internal/app/agentservice.go`) and `tonelab-cli undo` / `/undo` (`cmd/tonelab-cli`) still call `daw.Undo()` (`general.undoUp()`) directly as a DAW-level undo button and do not read from `Tools`'s `undoJournal`.
- Because the journal lives in memory (`Tools.journal` or per-connection `UndoSession`), closing the process or dropping an MCP session clears recorded undo history.

## Evidence

- Commits `d642fc6` (mixer journal and turn grouping), `7717d66` (plugin/send writes, `UndoSession`, `ScriptWrites`), and `0bcf48f` (`RunScript` grouping).
- `internal/agent/journal.go`: `undoJournal`, `UndoSession`, `GroupWrites`, `ScriptWrites`, `WriteFX`, `recordWrite`, `undoRecorded`.
- `internal/agent/tools.go`: `Tools.undo`.
- `internal/daw/flstudio_test.go`: `TestMixerJournalContract`, `TestSendAndPluginJournalContract`.
- `internal/mcpserver/mcpserver_test.go`: `TestMCPAndCodeModePreserveUnitsRemoveSendTransportAndJournal`, `TestToolWithoutArgumentsRuns`.
- Postmortem: [`docs/postmortems/fl-undo-loses-mixer-changes.md`](../postmortems/fl-undo-loses-mixer-changes.md).
