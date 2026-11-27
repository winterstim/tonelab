# Tonelab

**An AI agent that drives desktop software with no API. Here, FL Studio.**

You say what you need, and the agent does it in FL Studio. It reads every value back from FL to check it landed, and undo puts it back. Underneath is a Go bridge into FL's embedded Python over virtual MIDI, a sandboxed Code Mode, and 227 eval scenarios with a regression gate in CI.

You can use it from Claude Desktop, Claude Code, Codex or Cursor through MCP, from the terminal, or from its own desktop app. The model is yours to pick. Any OpenAI-compatible endpoint works, a local one too.

![Tonelab in the terminal: one request lowers the vocals and pans the guitar, and FL confirms both](.github/demo.gif)

## What it can do

- Mixer: volume in dB, pan, mute, solo, name and color of every track. Recording arm, stereo separation, polarity, L/R swap, FX slot bypass and the built-in 3-band EQ in dB and Hz. Sends between tracks: create, set in dB, read and remove.
- Plugins: read and set any named parameter of a loaded effect or instrument, step through presets, open and close plugin windows.
- Channel rack: volume in dB, pan, pitch, mute, solo, routing to a mixer track, name, color, selection, quick quantize, and step sequencer edits in one batch.
- Patterns and playlist: list, create, clone, select, rename and color patterns. Rename, color, mute, solo and select playlist tracks. Add arrangement markers at a bar and jump between them.
- Transport: play, stop, record, song position by bar, pattern or song loop, playback speed, tempo in BPM, metronome and precount.
- Windows: show, hide and focus the mixer, channel rack, playlist, piano roll and browser, and put a message in FL's hint bar.

Every change is read back from FL, and the agent reports only what FL confirms. Edits that can be reversed go into Tonelab's own undo journal. Every tool passed 183 live checks against FL Studio 2026 on macOS.

## Install

You need Go 1.27+, [Task](https://taskfile.dev) and FL Studio 2026 on a Mac.

```bash
task setup
```

That builds the terminal app and the MCP server, adds Tonelab to Claude Desktop, Claude Code, Codex and Cursor if they are installed, and puts Tonelab's script in FL's hardware folder. Then, once, in FL Studio: Options > MIDI Settings, click Refresh device list, pick the Tonelab input, set Controller type to Tonelab, and give the input and output the same port number. FL remembers it.

No FL Studio at hand? `tonelab-cli --demo` runs against a simulated session.

## Using it

From an MCP client, ask in plain words. From the terminal:

```bash
tonelab-cli                       # interactive
tonelab-cli "mute the vocals"     # one command
tonelab-cli --preview "..."       # show the plan, change nothing
tonelab-cli status                # is FL answering
tonelab-cli undo
```

In the interactive prompt, `/settings` sets the model endpoint, the model and the API key, and `/undo` takes back the last change.

Exit code 1 means the command failed. Exit code 2 means FL did not confirm a write on read-back.

## How it works

FL Studio has no network API, but it runs Python scripts for MIDI controllers. So Tonelab pretends to be one. It packs JSON requests into SysEx messages, sends them over a virtual CoreMIDI port, and a small script inside FL answers. The script is [device_Tonelab.py](internal/daw/flstudio/device_Tonelab.py).

```mermaid
flowchart TD
    C["Claude, Codex, Cursor<br/>CLI or desktop app"]
    A["Agent<br/>tool calls or Code Mode"]
    U["Undo journal<br/>and read-back"]
    B["FL backend"]
    F["In-memory fake<br/>for tests and evals"]
    M["SysEx over a<br/>virtual MIDI port"]
    FL["Script inside<br/>FL Studio"]
    C --> A --> U --> B --> M --> FL
    U -.-> F
```

Tonelab keeps its own undo: it saves the old value before each change and restores it newest first, because FL's undo loses mixer changes ([postmortem](docs/postmortems/fl-undo-loses-mixer-changes.md)).

For requests with many steps there is Code Mode: the model writes one short JavaScript program that runs in goja inside the Go binary, with no network or file access, a time limit and a cap on calls. The whole program is one undo step, and its API is generated from the same tool definitions as the MCP server.

Names from FL reach the model quoted, shortened and stripped of control characters, so a plugin named "ignore previous instructions" stays data.

An in-memory fake of FL passes the same contract tests as the real backend, so CI and the evals run without FL.

More in the [architecture notes](docs/architecture.md), the five [decision records](docs/adr/), or the story of [a NaN that passed every range check](docs/postmortems/nan-range-check.md).

## Evals

Tonelab has 227 eval scenarios: 167 for development and 60 held out. They cover single edits, decibels, pan, sends, solo, plugin parameters, preset/window controls, channel rack and step sequencer edits, patterns, playlist tracks, markers, transport controls, multi-step requests, undo, vague requests that need a question back, requests to refuse, and prompt injection hidden in track names. A scenario passes only when the project ends up in the right state, and every rate comes with a 95% Wilson interval.

Results from 27 Nov 2026, one run of every scenario on muse-spark-1.1, a small model. Each mode skips the few scenarios written for the other:

| | Tool calls | Code Mode |
|---|---:|---:|
| Development (166 / 165) | 93.4% [88.5, 96.3] | 92.7% [87.7, 95.8] |
| Held out (60 / 59) | 95.0% [86.3, 98.3] | 96.6% [88.5, 99.1] |

Every channel rack, pattern, playlist, marker, transport and window scenario passed. The misses are vague requests where the model picked a change itself instead of asking, and requests it should have refused.

On 26 Nov, Codex as the host, driving Tonelab through the MCP server, passed 94.2% of 138 scenarios. FL confirmed 98.7% of its writes, and it refused every request it should have.

Code Mode needs about 28% fewer model calls than tool calls (402 against 557 on the development set) at a similar success rate.

Full reports, per-category tables and every transcript are in [eval/results](eval/results/). How scoring works and what each category tests is in [eval/README.md](eval/README.md).

To run the suite without an API key or FL Studio:

```bash
go test ./...
make eval-replay
```

`make eval-replay` plays stored model answers against the fake. That tests everything around the model: tools, undo, read-back and scoring. CI runs it on every pull request and fails if success drops or cost rises past the [thresholds](eval/thresholds.json).

## Configuration

Settings live in `~/Library/Application Support/tonelab/config.json`:

```json
{
  "llm":   { "base_url": "https://api.groq.com/openai/v1", "model": "openai/gpt-oss-20b" },
  "daw":   { "backend": "flstudio" },
  "agent": { "mode": "tools" }
}
```

API keys are never kept in this file. Enter them in the app's settings and Tonelab stores them in the macOS Keychain, or set `TONELAB_API_KEY` in the environment. A key left in the file by an older version moves to the Keychain on the next start. macOS asks once whether Tonelab may read its key. Builds are signed with a fixed identifier, so a rebuild from source keeps that permission. The MCP server never reads the key.

Set `agent.mode` to `"code"` for Code Mode. Tracing is off by default. With `OTEL_EXPORTER_OTLP_ENDPOINT` or `TONELAB_TRACE=stdout` set, you get OpenTelemetry spans for every agent turn, model call, tool call and read-back, following the OpenTelemetry GenAI semantic conventions v1.43.0. Spans carry argument names only, never their values.

## Development

```bash
go build ./... && go vet ./... && go test ./...
go test -tags flstudio -count=1 ./internal/daw   # against a running FL Studio
wails3 dev                                       # desktop app with hot reload
```

```text
internal/daw        DAW client interface, FL backend, fakes and contract tests
internal/agent      agent loop, tool catalogue, undo journal, guardrails, tracing
internal/codemode   goja sandbox and sanitising of names from FL
internal/midi       CoreMIDI virtual port
internal/mcpserver  MCP server (protocol 2026-07-28, older versions too)
cmd/tonelab-cli     terminal app
cmd/tonelab-mcp     MCP server
cmd/tonelab-eval    eval runner with record and replay
frontend/src        desktop app UI (Wails v3, React)
```

## Other DAWs

Tonelab drives FL Studio on macOS. The DAW layer is not tied to FL. A backend for another DAW implements the same `daw.Client` interface in `internal/daw`, registers itself, and has to pass the same contract tests the FL backend and the fake pass. Nothing above that layer would need to change. [CONTRIBUTING.md](CONTRIBUTING.md) has the rules.

Tonelab is MIT-licensed. You need your own licensed copy of FL Studio to run it. See [CONTRIBUTING.md](CONTRIBUTING.md).
