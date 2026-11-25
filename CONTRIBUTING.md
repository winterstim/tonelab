# Contributing

## Setup

Requires macOS, FL Studio, Go 1.26+, Node 22+, and the [Wails v3 CLI](https://v3.wails.io/getting-started/installation/). `wails3 dev` runs the desktop app with hot reload; the config file is created on first launch at `~/Library/Application Support/tonelab/config.json`.

## Tests

`go test ./...` runs the full unit and contract suite with nothing external installed.

To run live tests against a running FL Studio instance on macOS:

```bash
go test -tags flstudio -count=1 -p 1 ./internal/daw
```

Use `-p 1` because FL Studio's MIDI controller script uses a single `Tonelab` virtual CoreMIDI port.

## Rules the code is held to

- Nothing above `internal/daw` embeds DAW-specific protocol details. Backends describe themselves through `Parameters()` and `FXChain()`.
- Code grows only when adding a DAW backend. Adding plugins or parameters requires no Go code changes, and no plugin name appears in the Go source.
- Fakes of external systems are held to the same contract as the real backend (`dawtest.AssertClientContract`) and model asynchronous behaviour where the real system is asynchronous.
- Outgoing FL Studio commands go through the closed allowlist in `internal/daw/flstudio/device_Tonelab.py` and `internal/daw/flstudio.go`.
- API keys never reach the frontend or logs.
- Comments explain why the code does something, in short, plain English.

## Pull requests

Branch from `main`, one topic per branch, small commits that each build. Ensure `go vet ./...` and `go test ./...` pass before opening a PR; the pull request template lists what to include.

## Adding a DAW backend

Implement `daw.Client` in `internal/daw`, register the backend in the registry, and run `dawtest.AssertClientContract` against it. Add a fake only if the real DAW can't run in CI, and hold the fake to the same contract. Say in the pull request which DAW version and OS you tested on live, and which tools the DAW's API can't support.
