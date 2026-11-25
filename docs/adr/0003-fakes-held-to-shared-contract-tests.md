# ADR 0003: Fakes Held to Shared Contract Tests

## Context

Testing `internal/agent`, `internal/mcpserver`, and `internal/app` without launching FL Studio requires an in-memory fake (`dawtest.Fake`). Early in development, an unconstrained fake accepted unknown parameter names and skipped validation that the real DAW backend rejected. As a result, agent error-recovery tests passed against the fake while failing against the real backend.

## Decision

Define one shared assertion suite, `dawtest.AssertClientContract(t, client)` in `internal/daw/dawtest/contract.go`, and run it unchanged against both the real `FLStudio` backend (backed by `fakeFL` over the SysEx link) and `dawtest.Fake`:

- Verifies that the client describes its own non-empty, uniquely named parameters.
- Verifies rejection of unknown parameters (`ErrUnknownParam`), wrong value kinds (`ErrParamKind`), track indices below 1 (`ErrInvalidTrack`), and out-of-range floats (`ErrValueOutOfRange`).
- Verifies that valid advertised parameters are accepted.

## Consequences

- A fake that is more permissive ("kinder") than the real backend fails `go test ./...` immediately.
- Agent recovery and refusal tests run quickly in CI without FL Studio installed while staying faithful to real backend errors.
- Any new invariant added to `daw.Client` is enforced in one place for every implementation.

## Evidence

- `internal/daw/dawtest/contract.go`: `AssertClientContract` and package comment documenting the failure mode it prevents.
- `internal/daw/dawtest/fake_test.go`: `TestFakeMeetsTheClientContract`.
- `internal/daw/flstudio_test.go`: runs `dawtest.AssertClientContract` against `FLStudio`.
- `tl-tasks/background-resume.md`: "It caught three divergences on its first run."
