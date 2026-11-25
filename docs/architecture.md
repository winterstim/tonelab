# Tonelab Architecture (FL Studio, macOS)

Tonelab is a natural-language agent for FL Studio on macOS, written in Go. Every write to FL Studio is confirmed by reading the value back from FL itself before the result is reported to the user.

## Components

| Component | Package / Entrypoint | Responsibility |
|---|---|---|
| **Agent Orchestrator** | `internal/agent/orchestrator.go` | Runs the OpenAI-compatible tool-calling loop at `temperature 0` (max 8 tool steps, max 4 schema-rejection retries, up to 5 short rate-limit waits). Holds bounded per-conversation memory (`maxRemembered = 4` exchanges; failed turns are omitted) and injects the last-known track list into the system prompt. Preview runs in a separate disarmed orchestrator and `Apply` replays the exact `PlannedCall` list verbatim. |
| **Tools** | `internal/agent/tools.go`, `internal/agent/fx.go` | Exposes `daw.Client` capabilities (`get_param`, `set_param`, `list_tracks`, `undo`, `list_fx`, `find_params`, `get_fx_param`, `set_fx_param`, plus optional web search). Holds no static parameter list; resolves names against `daw.ParametersOf`, coerces model inputs (`"0.5"`, `"true"`, `"50%"`), rejects `NaN`/`Inf` and unconvertible units (`"-6dB"`, `"440Hz"`), and returns structured `{Code, Message}` results rather than Go errors. |
| **FL Studio Backend** | `internal/daw/flstudio.go`, `internal/daw/registry.go` | Implements `daw.Client` (`Parameters`, `Tracks`, `SetParam`, `ReadParam`, `ConfirmParam`, `GetParam`, `SetTrackSendVolume`, `FXChain`, `SetFXParam`, `ConfirmFXParam`, `Play`, `Stop`, `Undo`, `Probe`). Normalizes track numbers (1-based) and values (`0.0`–`1.0`, folding FL's `-1..1` pan). Installs the embedded Python controller script idempotently to `~/Documents/Image-Line/FL Studio/Settings/Hardware/Tonelab/device_Tonelab.py`. |
| **FL Device Script** | `internal/daw/flstudio/device_Tonelab.py` | Runs inside FL Studio's embedded Python sandbox. Dispatches allowlisted operations (`ping`, `tracks`, `undo`, `play`, `stop`, `get`, `set`, `route`, `fx`, `params`, `fxget`, `fxset`) against FL's `mixer`, `channels`, `plugins`, `transport`, and `general` modules. |
| **MIDI Transport** | `internal/midi/port_darwin.go` | Creates the macOS CoreMIDI virtual port named `Tonelab` (`MIDISourceCreate` / `MIDIDestinationCreate`). Encodes and decodes 7-bit ASCII JSON payloads framed as SysEx (`0xF0 0x7D ... 0xF7`) matched by request `id` (~1 ms measured round trip on FL Studio 2026). |
| **MCP Server & Local Bridge** | `internal/mcpserver/`, `internal/mcplocal/`, `cmd/tonelab-mcp` | Exposes the exact same `agent.Tools` definitions over MCP (plus `daw_status` and `tonelab://status`, `tonelab://tracks`, `tonelab://tracks/{track}/fx` resources) with `ReadOnlyHint`, `DestructiveHint`, and `IdempotentHint` annotations, serialized via a mutex. `mcplocal` shares a single DAW connection over `127.0.0.1` using a private token in `daw-holder.json` so the desktop app, CLI, and external MCP clients can coexist. |
| **CLI** | `cmd/tonelab-cli` | Bubble Tea inline TUI (preserving terminal scrollback, six themes, `/preview`, `/apply`, `/undo`, conversation resume) and one-shot `--json` mode with structured exit codes (`1` on command failure, `2` if unconfirmed). Also provides `tonelab-cli mcp`. |
| **Desktop App** | `internal/app/`, `frontend/` | Wails v3 + React 19 + Tailwind v4 + shadcn/ui window. `AgentService` manages persisted conversations, the recent-actions journal, pending preview plans, `Stop` (cancels between tool calls), and direct `Undo` to the DAW. `SettingsService` stores configuration and keeps API keys out of responses. |

## Request Flow

```mermaid
sequenceDiagram
    actor User
    participant Orch as Agent Orchestrator
    participant Tools as agent.Tools
    participant FL as FLStudio Backend (Go)
    participant MIDI as CoreMIDI Virtual Port (SysEx)
    participant Py as device_Tonelab.py (FL Studio)

    User->>Orch: "Turn the bass down a bit and pan the hats left"
    Orch->>Tools: list_tracks / get_param (read current bass volume)
    Tools->>FL: ReadParam(track, "volume")
    FL->>MIDI: SysEx 0xF0 0x7D {"id":1,"op":"get",...} 0xF7
    MIDI->>Py: OnSysEx
    Py-->>MIDI: SysEx 0xF0 0x7D {"id":1,"value":0.8} 0xF7
    MIDI-->>FL: reply
    FL-->>Tools: 0.8
    Orch->>Tools: set_param(track, "volume", 0.65)
    Tools->>FL: SetParam(track, "volume", 0.65)
    FL->>MIDI: SysEx {"id":2,"op":"set","name":"volume","value":0.65}
    MIDI->>Py: mixer.setTrackVolume(track, 0.65)
    Py-->>MIDI: {"id":2,"ok":true}
    Tools->>FL: ConfirmParam(track, "volume", 700ms)
    FL->>MIDI: SysEx {"id":3,"op":"get","name":"volume"}
    MIDI->>Py: mixer.getTrackVolume(track)
    Py-->>MIDI: {"id":3,"value":0.65}
    FL-->>Tools: 0.65
    Tools-->>Orch: Applied {requested: 0.65, confirmed: 0.65}
    Orch-->>User: Confirmed changes from FL Studio's read-back
```

## The Confirmation Rule

Every write (`set_param` and `set_fx_param`) is read back from FL Studio before reporting back to the model and UI:

1. `Tools.confirm` calls `ConfirmParam` (bounded by `confirmTimeout = 700ms`; `ConfirmFXParam` for plugin parameters).
2. In FL Studio, `volume` and `pan` updates are visible on the next read, whereas `mute` and `solo` land on FL's own tick up to ~1 ms later. `ConfirmParam` tracks the requested value in `expected` and polls `get` until FL returns a matching reading (within `0.001` float tolerance) or the timeout expires.
3. The tool returns `{requested, confirmed}` when verified, or sets an explicit note stating the change is **unverified** if the DAW does not report it back. The UI (`ParamChange`) and model answer rest on FL's confirmed value, never on what was requested.

## Safety Rules

- **Allowlisted outgoing commands:** `device_Tonelab.py` dispatches only an explicit set of operations (`ping`, `tracks`, `undo`, `play`, `stop`, `get`, `set`, `route`, `fx`, `params`, `fxget`, `fxset`), and `get`/`set` resolve against closed `GET`/`SET` maps. No arbitrary code or project-destructive actions are exposed.
- **Disarmed preview & verbatim replay:** Preview mode uses a separate `Orchestrator` constructed with `NewPreviewTools` (`dryRun: true`). Reads still execute so the model inspects the real project, while changing tools return a `PlannedCall` description instead of writing. `Apply` replays those exact `PlannedCall` arguments verbatim rather than re-prompting the model.
- **Direct DAW undo:** Undo calls `general.undo()` directly in FL Studio rather than asking the model to invert its own actions, and is never automatically retried over the shared MCP bridge.
- **Input validation at both layers:** `asNumber` in `internal/agent/tools.go` and `validateNormalized` / `ConfirmFXParam` in `internal/daw` explicitly reject `NaN` and `Inf` as well as out-of-range values (`< 0` or `> 1`).
- **Bounded execution & safe cancellation:** The tool loop is capped at `maxSteps = 8`. Cancelling a turn (`Stop`) takes effect between tool calls so a SysEx frame is never interrupted mid-flight. Track, plugin, and parameter names from the project are sanitized via `asName` (length cap 80, control characters stripped) before entering the model context.

## What FL Studio Allows and Does Not Allow

**Allowed through FL Studio's scripting API:**
- Read and set mixer track `volume`, `pan`, `mute`, and `solo`.
- Set track-to-track send routing levels (`mixer.setRouteToLevel`).
- Enumerate channel-rack instruments routed to a mixer track (`(channel, -1)`) and mixer insert effect slots (10 slots per track; gaps are compacted into a contiguous chain while preserving underlying slot indices).
- Read and set parameters on loaded plugins by name (fetched in pages of up to 512 parameters, capped at 1024; parameter kinds are inferred from FL's value readout strings). VST instruments report parameter names (measured: 218 named parameters on Ample Guitar LP in 86 ms); Audio Unit wrappers typically leave parameter names blank (measured: 1 named parameter out of 4240 on an Audio Unit reverb), and wrapper MIDI CC entries are filtered out.
- Transport `play` and `stop`, and `general.undo()` into FL's own undo history.

**Not allowed by FL Studio's scripting sandbox:**
- Loading or instantiating new plugins on tracks or channels.
- Rendering or bouncing audio.
- Opening network sockets or local files from inside `device_Tonelab.py` (both return `NULL` in FL's Python environment, which is why SysEx over CoreMIDI is used).
- Programmatically binding the `Tonelab` virtual MIDI port in FL's MIDI Settings (the user enables and assigns the `Tonelab` input/output port once; FL attaches ~1 s after the port appears).

FL Studio MIDI scripting API v36 adds `mixer.getRouteToLevel`. Tonelab uses it
to confirm send writes and exposes `get_send_level` over MCP. If the script
cannot return a level, the write remains unverified.
