# ADR 0008: Allowlist of Outgoing Commands

## Context

Tonelab bridges natural-language input and untrusted project metadata (track names, plugin names, web pages) to a live FL Studio session containing unsaved user work. If the transport or controller script exposed generic action dispatchers or arbitrary Python evaluation, a prompt-injection payload in a track name or a malformed tool call could trigger destructive DAW actions (such as closing the project without saving or altering filesystem state).

## Decision

Enforce a closed allowlist of operations and parameters at the DAW/script boundary:

- `internal/daw/flstudio/device_Tonelab.py` dispatches only an explicit list of `op` strings inside `handle(request)`: `ping`, `tracks`, `undo`, `play`, `stop`, `get`, `set`, `route`, `fx`, `params`, `fxget`, and `fxset`. Unknown `op` values return `{"error": "unknown op ..."}`.
- Track parameter reads and writes resolve strictly against closed `GET` and `SET` dictionaries (`volume`, `pan`, `mute`, `solo`).
- Track indices are validated (`track >= 1` in Go; `0 <= track < mixer.trackCount()` in Python), and effect slots are validated through `slotOf` and `plugins.isValid`.
- Project text (`asName`) is stripped of control characters and capped at `maxNameLength = 80` before entering the model's context.

## Consequences

- Even if the LLM is misled by malformed input or project text, it cannot invoke any FL Studio action outside the allowlisted mixer, send, plugin-parameter, transport, and undo operations.
- Adding a new capability requires an explicit, reviewed change in both `device_Tonelab.py` and `internal/daw/flstudio.go`.

## Evidence

- `internal/daw/flstudio/device_Tonelab.py`: `GET`, `SET`, `handle`.
- `internal/daw/flstudio.go`: `flParameters`, `validateTrack`, `slotOf`.
- `internal/agent/tools.go`: `asName`, `maxNameLength`.
- `tl-tasks/background-resume.md`: "Safety by construction: outgoing commands allowlisted at the backend."
