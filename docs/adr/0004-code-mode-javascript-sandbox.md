# ADR 0004: Code Mode, a bounded goja JavaScript sandbox

## Context

Multi-step mixing requests ("drop the bass to 60% and boost Band 1 level on its EQ to 75%", "send vocals to lead at 20% and set lead reverb wet to 60%") require several sequential inspections and writes. In standard tool-calling mode (`ModeTools`), each inspection round trip resends the full conversation, system prompt, and tool schemas to the LLM. That inflates token usage and latency.

Exposing a script-execution mode (`run_script`) lets a model compose track lookups, relative parameter reads, loops, and writes in a single turn. Doing so safely requires keeping one tool catalog shared with MCP and agent tools, bounding CPU, memory, and DAW call count against untrusted or buggy scripts, and keeping read-back confirmation and undo journaling on every write.

## Decision

Tonelab adds a Code Mode runtime (`internal/codemode`) backed by a pure-Go ECMAScript engine (`github.com/dop251/goja`), driven directly from one canonical DAW tool catalog (`Tools.MCPDefinitions()` and `Tools.CallMCP()` in `internal/agent/daw_tools.go`).

`Tools.MCPDefinitions()` defines the canonical DAW tools (`list_tracks`, `get_param`, `set_param`, `list_fx`, `list_plugin_params`, `get_plugin_param`, `set_plugin_param`, `get_send_level`, `set_send_level`, `remove_send`, `transport_state`, `play`, `stop`, `undo`), filtered by backend capabilities. Both `internal/mcpserver` and `internal/codemode` generate their interfaces from this single slice: `mcpserver` registers MCP tools directly from it, and `codemode` dynamically builds both the runtime JS `daw` object and `APIDeclaration(defs)` from `[]codemode.ToolDef`.

`goja` embeds directly in the Go binary with zero CGO, zero subprocess or container overhead, deterministic per-call VM creation, and `vm.Interrupt` support for hard preemption. Each `Execute` call creates a fresh `goja.Runtime` with no network, filesystem, `require`, `fetch`, `XMLHttpRequest`, `WebSocket`, `process`, or timers. It blocks `eval` and `Function`, generator, and async constructors, wraps `Array`, `String.prototype.repeat`, `Array.prototype.join`, `ArrayBuffer`, `DataView`, and typed arrays to throw `RangeError` above `1 << 20` elements, and freezes `Object.prototype`, `Array.prototype`, `Function.prototype`, `String.prototype`, and `daw`. It caps script source at `32 KiB`, and uses `vm.Interrupt` to enforce a wall-clock timeout (default `2s`, error code `"script_timeout"`) and a `200`-call DAW budget returning `"call_budget_exceeded"` so scripts cannot catch and bypass limits.

Every JS `daw.*` call routes through `Tools.CallMCP`. That preserves write read-back confirmation (`ScriptResult.Changes`), project string sanitization (`sanitizeToolResult`), and Tonelab's reverse-order `undoJournal` (`GroupWrites` in `Tools.RunScript`). Backends implementing optional `daw.UndoGrouper` (`dawtest.Fake`) also collapse native backend undo steps. Backends without native transaction grouping (`daw.FLStudio`) report `UndoGrouped: false` with `UndoNote`, while Tonelab's own `undo` tool reverts the whole `GroupWrites` script in reverse order.

`agent.Config.Mode` (`"tools"` default or `"code"`, also configurable via `config.Agent.Mode`) switches `Orchestrator` between individual tool calls and `run_script`, while `mcpserver` exposes `run_script` alongside the canonical DAW tools.

## Consequences

- Multi-step mixing tasks complete in fewer LLM turns while executing the exact same underlying DAW operations (`DAWCalls`) and read-back confirmations.
- `TestMCPAndScriptAPIDoNotDrift` prevents divergence between MCP tools, the runtime JS `daw` object, and generated TypeScript declarations.
- On FL Studio, native FL undo (`general.undoUp()`) still has no transaction primitive (`UndoGrouped: false`), which is why Tonelab's `undo` tool relies on `GroupWrites` in `internal/agent/journal.go` (`ADR 0002`).

## Evidence

- `internal/codemode/codemode.go`, `internal/codemode/sanitize.go`, `internal/codemode/codemode_test.go`: `goja` sandbox, `APIDeclaration`, allocation/timeout/budget/prototype guards, and output sanitization.
- `internal/agent/daw_tools.go`, `internal/agent/orchestrator.go`: `MCPDefinitions`, `CallMCP`, `RunScript`, `ModeCode`, `DAWCalls`.
- `internal/daw/client.go`, `internal/daw/dawtest/fake.go`: `UndoGrouper`.
- `internal/mcpserver/mcpserver.go`, `internal/mcpserver/mcpserver_test.go`: `run_script` registration, rate limiting, and `TestMCPAndScriptAPIDoNotDrift`.
- `cmd/tonelab-eval/main.go`, `cmd/tonelab-eval/main_test.go`: `--mode tools|code|both`, `daw_calls`, and `compareTable`.
