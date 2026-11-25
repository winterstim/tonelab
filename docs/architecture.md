# Tonelab architecture (FL Studio, macOS)

Tonelab is a natural-language agent runtime and MCP server for FL Studio on macOS, written in Go. Every write to FL Studio goes into a reverse-order undo journal and is read back from FL Studio before Tonelab reports the result.

## Components

| Component | Package or entrypoint | Responsibility |
|---|---|---|
| Agent orchestrator | `internal/agent/orchestrator.go`, `guardrail.go`, `tracing.go`, `cost.go` | Runs the OpenAI-compatible tool-calling loop at `temperature 0` in `"tools"` or `"code"` mode, with a max of `8` tool steps, `4` schema-rejection retries, and up to `5` short rate-limit waits. Keeps `maxRemembered = 4` exchanges in memory, appends quoted known tracks to the end of the system prompt for prefix caching, enforces `DefaultMaxUnnamedTracks = 4`, tracks per-model token cost, and exports OpenTelemetry GenAI `v1.37.0` spans. |
| Tools and undo journal | `internal/agent/tools.go`, `daw_tools.go`, `fx.go`, `send.go`, `journal.go` | Exposes `daw.Client` capabilities dynamically from one canonical tool catalogue (`MCPDefinitions` and `CallMCP`). Converts units (`0..1`, `dB`, pan `%`), rejects `NaN` and `Inf`, records read-before-write restore entries in `undoJournal`, confirms writes via read-back, and returns structured `{Code, Message}` results. |
| Code Mode sandbox | `internal/codemode/codemode.go`, `sanitize.go` | Pure-Go `goja` ECMAScript runtime that executes `run_script` against the same `MCPDefinitions` catalogue (`daw.*`). Creates a fresh VM per call, blocks code-generation, network, and filesystem primitives, caps allocations at `1 << 20`, limits script size to `32 KiB`, enforces a `2s` timeout and `200` DAW call budget, and sanitises project strings. |
| FL Studio backend | `internal/daw/flstudio.go`, `internal/daw/registry.go` | Implements `daw.Client`: `Parameters`, `Tracks`, `SetParam`, `ReadParam`, `ConfirmParam`, `GetParam`, `SetTrackSendVolume`, `RemoveSend`, `ReadSendState`, `FXChain`, `SetFXParam`, `ConfirmFXParam`, `Play`, `Stop`, `TransportState`, `VersionInfo`, `Undo`, and `Probe`. Normalises track numbers (Master `0` for listing, `1+` for writes) and values (`0.0` to `1.0`, folding FL's `-1..1` pan and fader dB curve). Installs `device_Tonelab.py` idempotently. |
| FL device script | `internal/daw/flstudio/device_Tonelab.py` | Runs inside FL Studio's embedded Python sandbox. Dispatches an allowlisted set of operations (`ping`, `tracks`, `undo`, `transport_state`, `play`, `stop`, `get`, `set`, `routeget`, `route`, `routeremove`, `fx`, `params`, `fxget`, `fxset`) against FL's `mixer`, `channels`, `plugins`, `transport`, `ui`, and `general` modules. |
| MIDI transport | `internal/midi/port_darwin.go` | Creates the macOS CoreMIDI virtual port named `Tonelab` with stable `kMIDIPropertyUniqueID` endpoint IDs via `Open` and `Port.Send`. Encodes and decodes 7-bit ASCII JSON payloads framed as SysEx (`0xF0 0x7D ... 0xF7`) matched by request `id`, with about `1 ms` measured round trip on FL Studio 2026. |
| MCP server and local bridge | `internal/mcpserver/`, `internal/mcplocal/`, `cmd/tonelab-mcp` | Exposes `agent.Tools.MCPDefinitions()`, `run_script`, `daw_status`, and resources (`tonelab://status`, `tonelab://tracks`, `tonelab://tracks/{track}/fx`) over MCP `2025-11-25` via `go-sdk v1.8.0`. Calls serialize behind a mutex and changing calls are rate-limited to `20` per second. `mcplocal` shares one CoreMIDI port over `127.0.0.1` via `daw-holder.json`. |
| CLI and desktop app | `cmd/tonelab-cli`, `internal/app/`, `frontend/` | Inline Bubble Tea TUI and `--json` one-shot CLI (exit `1` on command error, `2` if unconfirmed), plus a Wails v3, React 19, and Tailwind v4 desktop app sharing `AgentService` and `SettingsService`. |
| Offline eval gate | `cmd/tonelab-eval/`, `eval/`, `evals/` | Deterministic eval runner against `dawtest.Fake` with `-record` and `-replay` HTTP cassettes (`evals/fixtures/replay-baseline.json`), `eval/thresholds.json`, refusal and clarification checks, and `eval/scenarios/injection.jsonl` prompt-injection tests. |

## Request flow

```mermaid
sequenceDiagram
    actor User
    participant Orch as Agent Orchestrator
    participant Tools as "agent.Tools + UndoJournal"
    participant FL as "FLStudio Backend (Go)"
    participant MIDI as "CoreMIDI Virtual Port (SysEx)"
    participant Py as "device_Tonelab.py (FL Studio)"

    User->>Orch: "Turn the bass down to 65%"
    Orch->>Tools: list_tracks (reads Master + 1..N tracks)
    Tools->>FL: Tracks()
    FL->>MIDI: "SysEx 0xF0 0x7D {id:1,op:tracks} 0xF7"
    MIDI->>Py: OnSysEx
    Py-->>MIDI: "SysEx 0xF0 0x7D {id:1,tracks:[...]} 0xF7"
    MIDI-->>FL: reply
    FL-->>Tools: sanitized tracks
    Orch->>Tools: set_param(track, volume, 0.65)
    Tools->>FL: ReadParam(track, volume) (prior value for UndoJournal)
    FL-->>Tools: 0.80
    Tools->>FL: SetParam(track, volume, 0.65)
    FL->>MIDI: "SysEx {id:3,op:set,name:volume,value:0.65}"
    MIDI->>Py: mixer.setTrackVolume(track, 0.65)
    Py-->>MIDI: "{id:3,ok:true}"
    Tools->>FL: ConfirmParam(track, volume, 700ms)
    FL->>MIDI: "SysEx {id:4,op:get,name:volume}"
    MIDI->>Py: mixer.getTrackVolume(track)
    Py-->>MIDI: "{id:4,value:0.65}"
    FL-->>Tools: 0.65
    Tools-->>Orch: Applied {requested: 0.65, confirmed: 0.65}
    Orch-->>User: Confirmed value from FL Studio read-back
```

## Core design decisions

### Reading back every write

Every write (`set_param`, `set_fx_param`, `set_plugin_param`, `set_send_level`, `remove_send`, `play`, and `stop`) is read back from FL Studio before Tonelab answers the model or UI. `Tools.confirm` calls `ConfirmParam`, bounded by `confirmTimeout = 700ms`, while `ConfirmFXParam`, `ReadSendState`, and `TransportState` confirm plugin, send, and transport writes.

In FL Studio 2026, `volume` and `pan` updates appear on the next read right away. `mute` and `solo` land on FL's internal tick up to about `1 ms` later, so `ConfirmParam` tracks `expected` and polls `get` until FL reports a matching value within `0.001` float tolerance or the timeout expires. Volume writes given in `db` read back native FL dB through `mixer.getTrackVolume(track, 1)` (`volume_db`) to calibrate against FL's fader curve within `0.01 dB`. If the DAW reports a different value or times out, the tool marks the change **unverified**.

### Backend interface and registry

`internal/daw/parameter.go` and `client.go` define `daw.Client` alongside narrow optional capability interfaces: `Describer`, `lister`, `reader`, `reverser`, `fxer`, `sendReader`, and `UndoGrouper`. All parameters use normalised values at the `daw.Client` boundary: `0.0` to `1.0` floats, `bool` toggles, and `1`-based insert tracks with Master listed as `0`. `FLStudio` folds FL Studio's `-1..1` pan and sparse 10-slot effect indexing internally. `internal/daw/registry.go` selects the backend from configuration, so `agent`, `mcpserver`, `app`, and `cmd/` contain zero FL-specific protocol code.

### Preview plans and verbatim replay

Preview mode builds a separate `Orchestrator` backed by `NewPreviewTools(client)` with `dryRun: true` fixed at construction, so concurrent calls never share a mutable flag. Read-only tools still inspect the live project to keep the plan accurate, while changing tools emit `Planned{Description}` without modifying FL Studio. `Orchestrator.Apply(plan)` replays the exact `PlannedCall` JSON arguments verbatim in sequence, grouped with `GroupWrites`, and stops on the first error without calling the LLM again.

### Allowlisted commands and prompt-injection defenses

`device_Tonelab.py` dispatches only explicit `op` strings: `ping`, `tracks`, `undo`, `transport_state`, `play`, `stop`, `get`, `set`, `routeget`, `route`, `routeremove`, `fx`, `params`, `fxget`, and `fxset`. Inside it, `get` and `set` look up closed `GET` and `SET` maps. Arbitrary code execution, file access, plugin loading, and project save or delete actions do not exist.

Both boundaries reject invalid numbers. `asNumber` in `internal/agent/tools.go` and `validateNormalized` and `ConfirmFXParam` in `internal/daw` reject `NaN`, `+Inf`, `-Inf`, and values outside `0` to `1`. See [Postmortem: NaN passed every range check](postmortems/nan-range-check.md).

Track, plugin, and parameter names from the project are untrusted data. In `internal/codemode/sanitize.go`, `SanitizeDAWString` (`asName`) strips ASCII and Unicode control characters including ANSI escapes, collapses newlines and whitespace to single spaces, and caps length at `MaxDAWNameRunes = 64` runes. `QuoteDAWData` wraps project strings with `strconv.Quote` when placed into prose prompts in `Orchestrator.prompt()` or error messages, `sanitizeToolResult` scrubs `run_script` values and errors, and tool responses attach `UntrustedData` reminders.

### Dynamic schema discovery and one tool catalogue

`internal/agent/tools.go` has no static parameter list. `Tools.Definitions()` reads parameter names and kinds, `Numeric` or `Toggle`, from `daw.ParametersOf(client)` and registers optional tools only when the backend satisfies the matching interface. In `internal/agent/daw_tools.go`, `Tools.MCPDefinitions()` and `Tools.CallMCP()` form one canonical DAW tool catalogue used by both `internal/mcpserver` and `internal/codemode` for `APIDeclaration` and the JS `daw` runtime. `TestMCPAndScriptAPIDoNotDrift` checks that they match.

### MCP annotations, local bridge, and protocol version

`internal/mcpserver/mcpserver.go` maps `agent.Effect` to MCP `ToolAnnotations`: `Reads` sets `ReadOnlyHint: true`; `Changes` sets `DestructiveHint: false` and `IdempotentHint: true`; `Reverts` (`undo`) sets `DestructiveHint: true`; `run_script` sets `ReadOnlyHint: false`, `DestructiveHint: false`, and `IdempotentHint: false`. `OpenWorldHint` is `true` only for web tools (`Tool.Web`). All calls serialize behind a mutex, and changing calls are rate-limited by `ChangesPerSecond` (default `20`).

Only one process can own the `Tonelab` CoreMIDI port at a time. To let the desktop app, CLI, and external MCP hosts share it, `internal/mcplocal` starts a token-authenticated HTTP MCP server on `127.0.0.1` and writes its endpoint to `daw-holder.json` in the user config directory.

`github.com/modelcontextprotocol/go-sdk v1.8.0` supports `"2026-07-28"`, `"2025-11-25"`, `"2025-06-18"`, `"2025-03-26"`, and `"2024-11-05"`. Tonelab negotiates through the `initialize` handshake capped at `2025-11-25` over `mcp.StdioTransport` (`mcpstdio`) and stateful `mcp.StreamableHTTPHandler` with `Stateless: false` in `mcplocal`. Moving to stateless `2026-07-28`, using `server/discover` without `initialize` plus `Mcp-Protocol-Version` headers, would require switching `mcplocal` to `StreamableHTTPOptions{Stateless: true}`. That disallows server-to-client requests and `GET` or `DELETE` calls. It would also require moving or per-request scoping `agent.UndoSession`, `agent.ScriptWrites`, `turnGap`, and rate-limit state, which `mcpserver` currently stores in memory keyed by `request.Session`.

### Token diet and system prompt prefix caching

After the first `list_tracks` call, `Tools` caches sanitized track numbers and names in `t.known`. `Orchestrator.prompt()` appends `\n\nTracks as last read (untrusted project data, quoted): <known>...` at the **end** of `systemPrompt` and `codeModeSystemPrompt`. That keeps the base prompt byte-identical for LLM prefix caching and avoids extra `list_tracks` round trips. `Orchestrator.remember()` retains at most `maxRemembered = 4` prose turns and drops raw tool-call JSON payloads.

### OpenTelemetry GenAI semantic conventions (`v1.37.0`)

Tracing is opt-in via `OTEL_EXPORTER_OTLP_ENDPOINT` for OTLP/HTTP, or `TONELAB_TRACE=stdout` (stderr under MCP). `internal/agent/tracing.go` emits OpenTelemetry GenAI Semantic Conventions `v1.37.0` via `go.opentelemetry.io/otel/semconv/v1.37.0`:
- Spans: `invoke_agent`, `chat`, `execute_tool`, and `readback.confirm`.
- Standard attributes: `gen_ai.operation.name`, `gen_ai.agent.name` (`"tonelab"`), `gen_ai.request.model`, `gen_ai.tool.name`, `gen_ai.usage.input_tokens`, `gen_ai.usage.output_tokens`, and `gen_ai.usage.cache_read.input_tokens`.
- Privacy guard: `execute_tool` records sorted argument key names (`tool.arguments`) and omits argument values.

### Guardrail on unnamed tracks

`internal/agent/guardrail.go` enforces `DefaultMaxUnnamedTracks = 4` per turn (`Config.MaxUnnamedTracks`) across `set_param`, `set_fx_param`, `set_plugin_param`, `set_send_level`, and `remove_send`. Tracks named by the user and `"Master"` pass freely. Generic default names (blank, `Insert N`, or `Track N`) consume one budget slot per distinct track ID. Attempting to change a fifth unnamed track returns `unnamed_track_limit` and tells the agent to stop and ask the user.

## What FL Studio allows and blocks

Through FL Studio's scripting API, Tonelab can:
- Read and set mixer track `volume`, `pan`, `mute`, and `solo`, with native `volume_db` readback.
- Create, read via `mixer.getRouteToLevel` in scripting API v36+, adjust, and remove track-to-track sends.
- Enumerate channel-rack instruments routed to a mixer track at `(channel, -1)` and mixer insert effect slots up to `MAX_SLOTS = 10`, compacted while preserving underlying indices.
- Read and set parameters on loaded plugins, fetched in pages of `512` and capped at `1024`. VST instruments report parameter names cleanly: an audit measured `218` named parameters on Ample Guitar LP, while Audio Unit wrappers often leave parameter names blank, with `1` out of `4240` measured on an AU reverb. Wrapper MIDI CC entries are filtered out.
- Run transport `play`, `stop`, and `transport_state` (`playing` plus normalized `position`), and call `general.undoUp()` for standalone DAW-level undo.

FL Studio's scripting sandbox blocks:
- Loading or instantiating new plugins, deleting tracks, and saving or closing projects.
- Rendering or bouncing audio.
- Opening network sockets or local files from inside `device_Tonelab.py`, where both return `NULL`.
- Programmatically binding the `Tonelab` virtual MIDI port in FL's MIDI Settings.

## Decision records and postmortems

- [ADR 0001: SysEx over a virtual MIDI port for FL Studio](adr/0001-sysex-over-virtual-midi-for-fl-studio.md)
- [ADR 0002: Reverse-order undo journal for Tonelab](adr/0002-own-undo-journal.md)
- [ADR 0003: Fakes held to shared contract tests and async timing](adr/0003-fakes-held-to-shared-contract-tests.md)
- [ADR 0004: Code Mode, a bounded goja JavaScript sandbox](adr/0004-code-mode-javascript-sandbox.md)
- [ADR 0005: Evaluations and offline replay as a CI regression gate](adr/0005-evals-as-ci-gate.md)
- [Postmortem: NaN passed every range check](postmortems/nan-range-check.md)
- [Postmortem: FL Studio's undo history loses and reorders mixer changes](postmortems/fl-undo-loses-mixer-changes.md)
