# ADR 0004: Asynchronous Fakes for Asynchronous Systems

## Context

FL Studio's MIDI bridge communicates asynchronously over CoreMIDI SysEx, and FL Studio applies certain changes (`mute`, `solo`) on its own internal tick rather than synchronously inside the setter call. An in-memory fake that answers synchronously in the same goroutine or applies every write instantaneously hides race conditions, premature read-backs, and timeout bugs until live testing.

## Decision

Keep test fakes asynchronous so they faithfully model transport latency and delayed state transitions:

- `fakeFL` in `internal/daw/flstudio_test.go` communicates over a channel-backed `midi.Link`, dispatches SysEx replies from a goroutine after a `time.Millisecond` delay, and applies `mute`/`solo` changes asynchronously via `f.later(...)` after `f.tick` (`5 * time.Millisecond`).
- Tests can stretch `fake.tick` (e.g., to `time.Second`) to verify that `ConfirmParam` returns FL's pre-change reading honestly when a write has not yet landed before timeout.

## Consequences

- Timing-sensitive bugs (such as reading back a stale value before FL's tick commits a mute/solo) are caught in fast unit tests without needing a live FL Studio instance.
- Tests must use proper synchronization and timeouts rather than assuming instant state visibility.

## Evidence

- `internal/daw/flstudio_test.go`: `fakeFL.Send` (goroutine + 1 ms reply delay), `fakeFL.later`, and `TestFLStudioConfirmReportsFLsAccountWhenTheSetDidNotLand`.
- `internal/daw/dawtest/contract.go`: package comment ("a fake that answered instantly hid a network round-trip").
- `tl-tasks/background-resume.md`: "Fakes of asynchronous systems are asynchronous, because a fake that answers instantly hides every timing question."
