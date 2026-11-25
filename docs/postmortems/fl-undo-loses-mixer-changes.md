# Postmortem: FL Studio's undo history loses and reorders mixer changes

## What happened

During a live audit against FL Studio 2026 on macOS on 25 Nov, three sequential mixer changes were sent to Insert 1 (`pan`, `volume`, and `mute`), followed by three `undo` calls. The expected order was `mute`, then `volume`, then `pan`. Instead, FL Studio reverted `volume` first, reverted `pan` twice, and never reverted `mute`.

## Root cause

Tonelab originally delegated the `undo` tool directly to FL Studio's global undo API (`general.undo()`, and later `general.undoUp()` after discovering `general.undo()` toggles between undo and redo). That approach had two structural flaws.

First, FL Studio's internal undo stack does not record every scripted mixer or plugin state transition faithfully, and it coalesces or reorders consecutive changes on its own stack. Second, FL Studio's global undo stack mixes manual UI clicks by the user with scripted changes from Tonelab. Popping FL's global stack can silently undo a manual edit made after Tonelab's command.

## Resolution

Commits `d642fc6` and `7717d66` replaced FL Studio's global undo stack with Tonelab's own reverse-order undo journal in `internal/agent/journal.go`, and `0bcf48f` brought Code Mode `run_script` grouping into it.

Before every mixer write (`setParam`), send write (`sendLevel`), or plugin parameter write (`WriteFX`), Tonelab reads the prior value and, for sends, the active routing state (`internal/agent/journal.go`, `tools.go`, `send.go`). If the state changed, `recordWrite` appends an `undoEntry{Track, Param, Value, restore}` closure to the active `undoGroup`, capped at `100` groups per journal. Calling `undo` (`Tools.undo` calls `undoRecorded`) pops the most recent `undoGroup`, replays each `restore` closure in reverse order, confirms every restored value via read-back (`ConfirmParam`, `ReadSendState`, `ConfirmFXParam`), and returns `{restored, confirmed}`.

`GroupWrites(ctx)` groups all writes within one agent turn via `Orchestrator.SendContext`, one applied preview plan via `Orchestrator.Apply`, or one Code Mode `RunScript` execution from commit `0bcf48f`. `mcpserver` isolates journals per MCP client connection using `UndoSession` (`s.journals` keyed by `request.Session`) and groups consecutive host calls carrying `_meta["tonelab/script-id"]` via `ScriptWrites`. On `*daw.FLStudio` and inside an MCP `UndoSession`, `Tools.undo` returns `nothing_to_undo` when the journal is empty and leaves FL Studio's global undo stack untouched.

Standalone direct-button `AgentService.Undo()` in the desktop app (`internal/app/agentservice.go`) and `tonelab-cli undo` / `/undo` (`cmd/tonelab-cli`) still invoke `daw.Undo()` (`general.undoUp()`) directly as a DAW-level undo button.

## Regression protection

- `internal/daw/flstudio_test.go`: `TestMixerJournalContract` and `TestSendAndPluginJournalContract` verify exact reverse-order restoration across mixer parameters, send routes (including unrouting newly created sends), and plugin parameters against both `FLStudio` (over `fakeFL`) and `dawtest.Fake`.
- `internal/agent/tools_test.go`: `TestUndoAsksTheDAWToReverse` and `TestUndoIsOfferedOnlyWhenSupported` verify undo capability registration and journal/DAW behavior.
- `internal/mcpserver/mcpserver_test.go`: `TestMCPAndCodeModePreserveUnitsRemoveSendTransportAndJournal` and `TestToolWithoutArgumentsRuns` verify `UndoSession` isolation, `ScriptWrites` grouping, `run_script` grouping, and `nothing_to_undo` on an empty MCP journal without touching `daw.Undo()`.
