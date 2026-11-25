# ADR 0001: Confirm Every Write by Read-Back

## Context

An LLM tool call that sends a mixer or plugin change to FL Studio can fail silently, land late, or be rounded/clamped by FL Studio or a plugin. If the agent reports success based solely on having sent the command, the user is told a change happened when FL Studio's state may differ.

Furthermore, measurements on FL Studio 2026 showed a timing asymmetry: `volume` updates are visible on the immediate next read, whereas `mute` and `solo` updates land on FL Studio's internal tick up to ~1 ms later. A single immediate read after a `mute` or `solo` write can return the pre-change value.

## Decision

Every write in `internal/agent/tools.go` (`set_param` and `set_fx_param`) must be followed by a read-back from FL Studio before returning to the model or UI:

- `Tools.confirm` calls `ConfirmParam` (bounded by `confirmTimeout = 700ms`); `set_fx_param` calls `ConfirmFXParam`.
- `FLStudio.ConfirmParam` (`internal/daw/flstudio.go`) records the requested value in `expected` and polls `get` until FL Studio returns a matching value (within `0.001` float tolerance) or the timeout expires.
- The tool returns `{requested, confirmed}` with FL Studio's own reading, or an explicit `"unverified"` note if the backend could not confirm it.

## Consequences

- Every write costs at least one extra round trip (~1 ms over CoreMIDI SysEx in FL Studio), which is negligible at interactive speeds.
- The UI (`ParamChange`) and model responses are grounded in FL Studio's actual state rather than optimistic assumptions.
- Plugins or parameters that quantize or round values report the true quantized value back to the user.

## Evidence

- `internal/daw/flstudio.go`: `ConfirmParam`, `same`, and `ConfirmFXParam`.
- `internal/agent/tools.go`: `Applied`, `confirm`, and `confirmTimeout`.
- `internal/daw/flstudio_test.go`: `TestFLStudioConfirmReportsFLsAccountWhenTheSetDidNotLand` (models the 1-tick delay on `mute`/`solo`).
