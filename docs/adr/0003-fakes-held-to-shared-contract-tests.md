# ADR 0003: Fakes held to shared contract tests and async timing

## Context

Testing `internal/agent`, `internal/mcpserver`, `internal/codemode`, and `internal/app` without launching FL Studio requires an in-memory fake (`dawtest.Fake`). Testing `internal/daw.FLStudio` over SysEx requires an in-process FL protocol emulator (`fakeFL`). Two failure modes emerged when fakes were unconstrained:

1. An overly permissive fake accepted unknown parameter names and skipped validation that the real backend rejected, so agent recovery tests passed against the fake while failing against FL Studio.
2. FL Studio's MIDI bridge communicates asynchronously over CoreMIDI SysEx. FL Studio also applies certain changes, such as `mute` and `solo`, on its own internal tick about 1 ms after the setter call returns. A fake that answers synchronously or applies every write instantaneously hides race conditions, premature read-backs, and timeout bugs until live testing.

## Decision

Both real backends and test fakes are held to shared contract suites, and protocol fakes preserve asynchronous timing.

In `internal/daw/dawtest/contract.go`, `dawtest.AssertClientContract(t, client)` runs unchanged against both `dawtest.Fake` and `FLStudio` backed by `fakeFL` over `midi.Link`. It verifies self-described unique parameters, valid writes, and rejection of unknown parameters (`ErrUnknownParam`), wrong value kinds (`ErrParamKind`), invalid track indices (`ErrInvalidTrack`), and out-of-range or non-finite floats (`ErrValueOutOfRange`).

In `internal/daw/flstudio_test.go`, mixer, send routing, dB calibration, transport, and reverse-order undo journal behavior are tested with shared assertions against both `FLStudio` over `fakeFL` and `dawtest.Fake` (`TestMixerJournalContract`, `TestSendAndPluginJournalContract`).

`fakeFL` in `internal/daw/flstudio_test.go` communicates over a channel-backed `midi.Link`, dispatches SysEx replies from a goroutine after a `time.Millisecond` delay, and applies `mute` and `solo` updates asynchronously via `f.later(...)` after `f.tick` (`5 * time.Millisecond`). In `TestFLStudioConfirmReportsFLsAccountWhenTheSetDidNotLand`, tests stretch `fake.tick` to `time.Second` to verify that `ConfirmParam` returns FL's pre-change reading honestly when a write has not landed before timeout.

## Consequences

- A fake that is more permissive ("kinder") than the real backend fails `go test ./...` immediately.
- Timing-sensitive bugs, such as reading back a stale value before FL's tick commits `mute` or `solo`, are caught in fast unit tests without a live FL Studio instance.
- Any new invariant added to `daw.Client` or the undo journal is enforced in one place for every implementation.

## Evidence

- `internal/daw/dawtest/contract.go`: `AssertClientContract` and package comment.
- `internal/daw/dawtest/fake_test.go`: `TestFakeMeetsTheClientContract`.
- `internal/daw/flstudio_test.go`: `fakeFL.Send` (goroutine + 1 ms delay), `fakeFL.later`, `TestFLStudioConfirmsAToggleAfterFLsTick`, `TestFLStudioConfirmReportsFLsAccountWhenTheSetDidNotLand`, `TestMixerJournalContract`, `TestSendAndPluginJournalContract`.
