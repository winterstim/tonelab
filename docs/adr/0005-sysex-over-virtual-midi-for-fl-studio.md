# ADR 0005: SysEx Over a Virtual MIDI Port for FL Studio

## Context

FL Studio exposes its internal control API (`mixer`, `channels`, `plugins`, `transport`, `general`) to Python controller scripts running inside FL Studio's embedded Python interpreter. Measurements of FL Studio's Python sandbox showed that both `socket` and file I/O return `NULL`, leaving no TCP, UDP, HTTP, or named-pipe transport available from inside the script.

## Decision

Use MIDI System Exclusive (SysEx) messages over a macOS CoreMIDI virtual port named `Tonelab`:

- `internal/midi/port_darwin.go` creates the virtual CoreMIDI source and destination endpoints using `MIDIClientCreate`, `MIDISourceCreate`, and `MIDIDestinationCreate`.
- `internal/daw/flstudio.go` embeds `device_Tonelab.py` and installs it idempotently into `~/Documents/Image-Line/FL Studio/Settings/Hardware/Tonelab/`.
- Messages carry one JSON object per SysEx frame, wrapped with `0xF0 0x7D` (non-commercial manufacturer ID) and terminated by `0xF7`, with non-ASCII runes escaped as `\uXXXX` so every payload byte stays 7-bit (`< 0x80`).
- Concurrent requests are correlated by an integer `id` echoed in the reply. Parameter discovery is paginated (`flParamPage = 512`, script default `256`) to stay well below FL's 64–128 KB SysEx buffer limit.

## Consequences

- Zero network or filesystem dependencies inside FL Studio's sandbox.
- Measured round-trip latency is ~1 ms on FL Studio 2026.
- Because the virtual port exists only while Tonelab runs, the user must assign the `Tonelab` port once in FL Studio's MIDI Settings; FL attaches to the port ~1 s after it appears.
- All strings crossing the bridge must be 7-bit ASCII-encoded (`asciiJSON`).

## Evidence

- `internal/daw/flstudio.go`: `flTag`, `asciiJSON`, `flParamPage`, `Install`.
- `internal/daw/flstudio/device_Tonelab.py`: `TAG = bytes([0xF0, 0x7D])`, `OnSysEx`, `reply`, `params` pagination.
- `internal/midi/port_darwin.go`: CoreMIDI `tonelabOpen`, `tonelabSend`.
- `internal/daw/README.md`: "FL's Python has neither sockets nor files (measured: both return NULL)", "about 1 ms".
