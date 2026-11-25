# ADR 0002: Single DAW Interface and Registry

## Context

Tonelab's agent orchestrator, tool layer, CLI, MCP server, and desktop services all need to query tracks, read/write mixer parameters, inspect plugin chains, control transport, and trigger undo. Coupling those upper layers to FL Studio's SysEx protocol or specific plugin structures would make testing harder and force changes across every surface whenever DAW capabilities evolve.

## Decision

Define a single `daw.Client` interface (plus narrow optional capabilities like `Describer`, `lister`, `reader`, `reverser`, and `fxer` checked at the boundary) and a central registry in `internal/daw/registry.go`:

- All mixer parameters are normalized at the `daw.Client` boundary (`0.0`–`1.0` for numeric values, `bool` for toggles, 1-based track numbers). Backend-specific shapes (such as FL Studio's `-1..1` pan and sparse 10-slot effect indexing) are folded inside `FLStudio`.
- `internal/daw/registry.go` maps backend names to their transport (`MIDI` for `flstudio`) so startup opens the backend from configuration rather than hardcoding it in `internal/app` or `cmd/`.

## Consequences

- Upper layers (`internal/agent`, `internal/mcpserver`, `internal/app`, `cmd/`) contain zero FL-specific protocol code.
- Lines of code scale with the number of DAW backends, never with the number of plugins, parameters, tracks, or projects.
- Optional interfaces allow `agent.Tools` to omit unsupported tools rather than offering tools that always fail.

## Evidence

- `internal/daw/registry.go`: `Transport`, `NewMIDI`, `Backends`.
- `internal/daw/parameter.go`: `Client`, `Describer`, `ParametersOf`.
- `internal/daw/flstudio.go`: `var _ Client = (*FLStudio)(nil)`, normalizing FL's pan and effect slots behind `Client`.
- `internal/daw/README.md`: "lines of code grow with the number of DAWs, never with the number of plugins, parameters, tracks or projects."
