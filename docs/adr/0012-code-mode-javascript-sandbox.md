# ADR 0012: Code Mode — Bounded `goja` JavaScript Sandbox over Canonical DAW Tools

## Context

Multi-step mixing requests ("drop the bass to 60% and boost Band 1 level on its EQ to 75%", "send vocals to lead at 20% and set lead reverb wet to 60%") require several sequential inspections and writes. In standard tool-calling mode (`ModeTools`), each inspection round trip resends the full conversation, system prompt, and tool schemas to the LLM, inflating token usage and latency.

Exposing a script-execution mode (`run_script`) lets a model compose track lookups, relative parameter reads, loops, and writes in a single turn. Doing so safely requires avoiding a second tool catalog that could drift from MCP/agent tools, bounding CPU, memory, and DAW call count against untrusted or buggy scripts, and preserving read-back confirmation on every write.

## Decision

Add a Code Mode runtime (`internal/codemode`) backed by a pure-Go ECMAScript engine (`github.com/dop251/goja`), driven directly from one canonical DAW tool catalog (`Tools.MCPDefinitions()` and `Tools.CallMCP()` in `internal/agent/daw_tools.go`):

- **Single source of truth**: `Tools.MCPDefinitions()` defines the canonical DAW tools (`list_tracks`, `get_param`, `set_param`, `list_fx`, `list_plugin_params`, `get_plugin_param`, `set_plugin_param`, `get_send_level`, `set_send_level`, `play`, `stop`, `undo`), filtered by backend capabilities. Both `internal/mcpserver` and `internal/codemode` generate their interfaces from this single slice—`mcpserver` registers MCP tools directly from it, and `codemode` dynamically builds both the runtime JS `daw` object and `APIDeclaration(defs)` from `[]codemode.ToolDef`.
- **Why `goja`**: `goja` embeds directly in the Go binary with zero CGO, zero subprocess/container overhead, deterministic per-call VM creation, and `vm.Interrupt` support for hard preemption.
- **Sandbox & resource limits**: Each `Execute` call creates a fresh `goja.Runtime` with no network, filesystem, `require`, `fetch`, `XMLHttpRequest`, `WebSocket`, `process`, or timers; blocks `eval` and `Function` / generator / async constructors; wraps `Array`, `String.prototype.repeat`, `Array.prototype.join`, `ArrayBuffer`, `DataView`, and typed arrays to throw `RangeError` above `1 << 20` elements; freezes `Object.prototype`, `Array.prototype`, `Function.prototype`, `String.prototype`, and `daw`; caps script source at `32 KiB`; enforces a wall-clock timeout (default `2s`, error code `"script_timeout"`) and a DAW call budget (default `200`, error code `"call_budget_exceeded"`) via `vm.Interrupt` so scripts cannot catch and bypass limits.
- **Read-back confirmation & undo grouping**: Every JS `daw.*` call routes through `Tools.CallMCP`, preserving write read-back confirmation (`ScriptResult.Changes`). Optional `daw.UndoGrouper` (`BeginUndoGroup` / `EndUndoGroup`) collapses an entire script into one undo step on supporting backends (`dawtest.Fake`). Backends without transaction grouping (such as `daw.FLStudio`, whose Python MIDI API lacks transaction undo grouping) still execute the script and report `UndoGrouped: false` with a clear `UndoNote`.
- **Mode selection & MCP integration**: `agent.Config.Mode` (`"tools"` default or `"code"`, also configurable via `config.Agent.Mode`) switches `Orchestrator` between individual tool calls and `run_script`, while `mcpserver` offers `run_script` (marked non-read-only, non-idempotent, rate-limited as a changing call) alongside the canonical DAW tools.

## Consequences

- Multi-step mixing tasks complete in two LLM turns (one `run_script` call plus summary) instead of four or more sequential tool-calling round trips, while executing the exact same underlying DAW operations (`DAWCalls`) and read-back confirmations.
- `TestMCPAndScriptAPIDoNotDrift` prevents divergence between MCP tools, the runtime JS `daw` object, and generated TypeScript declarations.
- On FL Studio, individual writes inside a script still create individual FL Studio undo entries because FL's controller script API provides no undo transaction primitive; `ScriptResult.UndoGrouped` and `ScriptResult.UndoNote` surface this honestly rather than hiding it.

## Evidence

- `internal/codemode/codemode.go`, `internal/codemode/codemode_test.go`: `goja` sandbox, `APIDeclaration`, allocation/timeout/budget/prototype guards, and undo-grouping tests.
- `internal/agent/daw_tools.go`, `internal/agent/orchestrator.go`: `MCPDefinitions`, `CallMCP`, `RunScript`, `ModeCode`, `DAWCalls`.
- `internal/daw/client.go`, `internal/daw/dawtest/fake.go`: `UndoGrouper`.
- `internal/mcpserver/mcpserver.go`, `internal/mcpserver/mcpserver_test.go`: `run_script` registration, rate limiting, and `TestMCPAndScriptAPIDoNotDrift`.
- `cmd/tonelab-eval/main.go`, `cmd/tonelab-eval/main_test.go`: `--mode tools|code|both`, `daw_calls`, and `compareTable`.
