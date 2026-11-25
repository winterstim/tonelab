# ADR 0010: MCP Tool Hints and Direct Undo Instead of Per-Call Prompts

## Context

DAW mixing involves many small, frequent parameter tweaks ("turn bass down", "pan hats left", "try a little more reverb"). Prompting the user for manual permission before every single fader move makes natural-language mixing tedious, yet MCP hosts and desktop clients still need to distinguish safe read-only queries from state mutations and non-idempotent reverts.

## Decision

Annotate every tool with explicit effect metadata (`Reads`, `Changes`, `Reverts`) and map those directly to MCP `ToolAnnotations` in `internal/mcpserver/mcpserver.go`, relying on fast DAW-native undo (`ADR 0007`) instead of per-parameter confirmation prompts in Tonelab's own UI:

- `Reads` (`get_param`, `list_tracks`, `list_fx`, `find_params`, `get_fx_param`, `daw_status`) → `ReadOnlyHint: true`.
- `Changes` (`set_param`, `set_fx_param`) → `DestructiveHint: false`, `IdempotentHint: true` (setting a value replaces a value that FL Studio's undo stack can restore, and repeating the call produces the same state).
- `Reverts` (`undo`) → `DestructiveHint: true` (repeating it takes back an earlier user or agent change).
- `OpenWorldHint` is `false` for all DAW tools and `true` only for web search/fetch tools.
- Users who still want pre-execution review use Preview mode (`ADR 0006`) rather than per-call modal dialogs.

## Consequences

- MCP clients (Claude Desktop, Cursor, Codex) can execute reads automatically, prompt once or allow-list idempotent mixer writes according to host policy, and treat `undo` carefully.
- Inside Tonelab's CLI and desktop app, commands flow smoothly with one-click recovery via FL Studio's undo history.

## Evidence

- `internal/agent/tools.go`: `Effect` (`Reads`, `Changes`, `Reverts`), `Tool.Effect`, `Tool.Web`.
- `internal/mcpserver/mcpserver.go`: `toolOf`, `daw_status`.
- `tl-tasks/background-resume.md`: "Undo instead of per-parameter permission prompts was a deliberate product decision: a DAW user expects it done, and a mistake should cost a click."
