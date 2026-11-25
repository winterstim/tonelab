# ADR 0009: Tool Schemas Generated from the Backend's Own Parameter List

## Context

Hardcoding DAW parameter names and types inside `internal/agent` creates two copies of the truth that inevitably drift apart. It also forces agent code changes whenever a backend adds or removes parameters, and prevents the agent from giving accurate refusal messages when a model sends an unsupported parameter name.

## Decision

Have `internal/agent.Tools` hold no static parameter list of its own; instead, generate tool descriptions, resolution, coercion, and refusal messages dynamically from `daw.ParametersOf(client)`:

- `FLStudio.Parameters()` (`internal/daw/flstudio.go`) returns `flParameters` (`volume`, `pan`, `mute`, `solo`, `send` with their `Kind` and `Readable` flags).
- `Tools.Definitions()` builds `get_param` and `set_param` descriptions from `t.parameterNames()` and only registers optional tools (`undo`, `list_tracks`, `list_fx`/`find_params`/`get_fx_param`/`set_fx_param`) when the backend satisfies the corresponding interface (`reverser`, `lister`, `fxer`).
- `Tools.coerce` inspects `daw.FindParameter(t.daw, name)` to apply `Numeric` (`"0.5"`, `"50%"`) or `Toggle` (`"true"`, `1`, `"yes"`) coercion and returns exact kind-specific error messages on mismatch.
- Plugin parameters are likewise never hardcoded: `FXChain` enumerates loaded plugins and their parameter names at runtime from FL Studio.

## Consequences

- A single source of truth (`internal/daw`) governs what parameters exist, their kinds, and whether they can be read back.
- Refusals name the exact parameters and kinds the backend supports, helping the model recover in one step.
- `param_name` remains a string in the JSON schema (with valid names in the tool description) rather than a static enum, keeping schemas backend-driven.

## Evidence

- `internal/daw/parameter.go`: `Parameter`, `Describer`, `ParametersOf`, `FindParameter`.
- `internal/daw/flstudio.go`: `flParameters`, `Parameters()`.
- `internal/agent/tools.go`: `Tools.Definitions`, `parameterNames`, `coerce`.
- `internal/agent/README.md`: "`Tools` holds no parameter list; names resolve against the backend."
