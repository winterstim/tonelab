# ADR 0001: SysEx over a virtual MIDI port for FL Studio

## Context

FL Studio exposes its internal control API (`mixer`, `channels`, `plugins`, `transport`, `general`) to Python controller scripts running inside FL Studio's embedded Python interpreter. Measurements of FL Studio's Python sandbox showed that both `socket` and file I/O return `NULL`. No TCP, UDP, HTTP, or named-pipe transport works from inside the script.

## Decision

Tonelab communicates using MIDI System Exclusive (SysEx) messages over a macOS CoreMIDI virtual port named `Tonelab`.

`internal/midi/port_darwin.go` (`Open`, `Port.Send`, `endpointIDs`) creates virtual CoreMIDI source and destination endpoints with stable `kMIDIPropertyUniqueID` values so FL Studio can reattach across process restarts. `internal/daw/flstudio.go` embeds `device_Tonelab.py` and installs it idempotently into `~/Documents/Image-Line/FL Studio/Settings/Hardware/Tonelab/`.

Messages carry one JSON object per SysEx frame, wrapped with the non-commercial manufacturer ID `0xF0 0x7D` and terminated by `0xF7`. Non-ASCII runes are escaped as `\uXXXX` via `asciiJSON` so every payload byte stays 7-bit, below `0x80`. Concurrent requests are correlated by an integer `id` echoed in the reply. Parameter discovery is paginated (`flParamPage = 512`, script default `256`, capped at `flMaxParams = 1024`) to stay well below FL's 64 to 128 KB SysEx buffer limit.

## Consequences

- `device_Tonelab.py` has zero network or filesystem dependencies inside FL Studio's sandbox.
- Measured round-trip latency is ~1 ms on FL Studio 2026.
- Because the virtual port exists only while Tonelab runs, the user must enable and assign the `Tonelab` input and output ports once in FL Studio's MIDI Settings; FL attaches ~1 s after the port appears.
- Only one process can hold the CoreMIDI port at a time, so `internal/mcplocal` bridges multiple CLI and MCP clients over `127.0.0.1` via `daw-holder.json`.
- All strings crossing the bridge must be 7-bit ASCII-encoded via `asciiJSON`.

## Evidence

- `internal/daw/flstudio.go`: `flTag`, `asciiJSON`, `flParamPage`, `flMaxParams`, `Install`.
- `internal/daw/flstudio/device_Tonelab.py`: `TAG = bytes([0xF0, 0x7D])`, `OnSysEx`, `reply`, `params` pagination.
- `internal/midi/port_darwin.go`: `Open`, `Port.Send`, `endpointIDs`.
- `internal/daw/README.md`: "FL's Python has neither sockets nor files (measured: both return NULL)", "about 1 ms".
