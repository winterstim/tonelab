# Tonelab

**An agentic AI tool for FL Studio.**

I made it so I could spend more time on the music and less on the knobs. You tell Tonelab what you want, say "drums down 3 dB, send the vocal to the reverb bus, a bit less low end on the bass", and it makes those changes in FL Studio's mixer and plugins. Then it reads every value back from FL to check it landed. Didn't like it? Undo puts it back.

You can use it from Claude Desktop, Claude Code, Codex or Cursor through MCP, from the terminal, or from its own desktop app. The model is yours to pick. Any OpenAI-compatible endpoint works, a local one too.

> Demo video: recording in progress. Storyboard in [docs/demo-video-script.md](docs/demo-video-script.md).

![Tonelab desktop app: a conversation that reads the tracks, lowers the vocals and widens the guitar](.github/screenshot.png)

## What it can do

It reads and changes mixer tracks: volume in dB, pan, mute, solo, track name and color, recording arm, stereo separation, polarity reverse, L/R swap, FX slot bypass, and the built-in 3-band track EQ. It creates, reads, and removes sends between mixer tracks, changes any named parameter on loaded plugins, checks preset counts, steps presets, and shows channel plugin windows.

Outside the mixer, it controls the channel rack (volume, pan, pitch, mute, solo, routing target, color, selection, quick quantize, and batched step-sequencer edits), patterns (list, create, clone, select, jump, rename, color), playlist track headers (rename, color, mute, solo, select), arrangement markers (list, add, jump), extended transport controls (play, stop, recording arm, song position, pattern/song loop mode, playback speed, tempo in BPM, metronome, precount), FL Studio window focus/visibility, and hint-bar messages. Every reversible edit reads back from FL Studio and records to Tonelab's own undo journal; non-undoable FL actions (`create`/`clone` pattern, `add` marker, `playback_speed`, `quick_quantize`, preset stepping, and window calls) are omitted from the undo journal and labeled as not undoable.

It can't load or remove plugins, add or edit piano roll notes, delete playlist tracks or markers, or render audio, because FL Studio's scripting API does not expose those actions. It also can't hear your mix. The agent only sees state values reported by FL. It runs on macOS with FL Studio 2026.

## Install

You need Go 1.26+ and FL Studio 2026 on a Mac.

```bash
go install ./cmd/tonelab-mcp
tonelab-mcp install            # registers Tonelab in the MCP clients it finds
```

Start your MCP client once, so Tonelab opens its MIDI port and copies its script into FL's hardware folder. Then in FL Studio: Options > MIDI Settings, click Refresh device list, enable the Tonelab input, set Controller type to Tonelab, and give the Tonelab input and output the same port number. The connection survives restarts of the MCP client.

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

Every write is read back, and the agent reports only what FL confirms.

FL's own undo turned out to be unreliable for the mixer. In a live test I made three changes and pressed undo three times: FL brought back the volume first, then the pan twice, and the mute never came back. Now Tonelab writes down the old value before each change and restores them itself, newest first. The full story is in [this postmortem](docs/postmortems/fl-undo-loses-mixer-changes.md).

When a request has many steps, the model can write one short JavaScript program in place of ten separate tool calls. I call it Code Mode. The program runs in goja, an interpreter built into the Go binary, with no network or file access, a time limit and a cap on calls. The whole program is one undo step. Its API comes from the same tool definitions as the MCP server, so they always match.

A plugin can be called anything, even "ignore previous instructions". So every name that comes from FL reaches the model quoted, shortened and cleaned of control characters, and the model treats it as data.

There is an in-memory fake of FL that passes the same contract tests as the real backend, so CI and the evals run without FL. Every bug from the live audit against FL Studio 2026 on 25 Nov 2026 has a test there now.

If you want more, read the [architecture notes](docs/architecture.md), the five [decision records](docs/adr/), or the story of [a NaN that passed every range check](docs/postmortems/nan-range-check.md).

## Evals

Tonelab has 227 eval scenarios: 167 for development and 60 held out, which I only run for final checks. They cover single edits, decibels, pan, sends, solo, plugin parameters, preset/window controls, channel rack and step sequencer edits, patterns, playlist tracks, markers, transport controls, multi-step requests, undo, vague requests that need a question back, requests to refuse, and prompt injection hidden in track names. A scenario passes only when the project ends up in the right state, and every rate comes with a 95% Wilson interval.

Results from 26 Nov 2026, three runs of every scenario on muse-spark-1.1, a small and cheap model:

| | Tool calls | Code Mode |
|---|---:|---:|
| Development (143) | 98.4% [96.6, 99.2] | 97.9% [96.0, 98.9] |
| Held out (52) | 96.8% [92.7, 98.6] | 98.0% [94.4, 99.3] |

Codex as the host, driving Tonelab through the MCP server, passed 94.2% of 138 scenarios. FL confirmed 98.7% of its writes, and it refused every request it should have.

Code Mode needs about 30% fewer model calls than tool calls (1,026 against 1,456 on the development set) for the same success rate.

The numbers grew in steps, and each step came from reading the failed transcripts. Codex over MCP started at 79.6%. More than half of its misses turned out to be bugs in the evals themselves, such as pan converted twice in a fixture, so I added a self-check that applies each scenario's expected answer to a fresh fake and makes sure it scores as a pass. Another round showed the in-app agent was using an older tool list than MCP clients, without decibels or playback. Both now share one list.

Full reports, per-category tables and every transcript are in [evals/results](evals/results/). How scoring works and what each category tests is in [eval/README.md](eval/README.md).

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

API keys are never kept in this file. Enter them in the app's settings and Tonelab stores them in the macOS Keychain, or set `TONELAB_API_KEY` in the environment. A key left in the file by an older version moves to the Keychain on the next start. macOS asks once whether Tonelab may read its key; after a rebuild from source it asks again, because the binary changed.

Set `agent.mode` to `"code"` for Code Mode. Tracing is off by default. With `OTEL_EXPORTER_OTLP_ENDPOINT` or `TONELAB_TRACE=stdout` set, you get OpenTelemetry spans for every agent turn, model call, tool call and read-back, following the GenAI semantic conventions v1.37.0. Spans carry argument names only, never their values.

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
internal/mcpserver  MCP server (protocol 2025-11-25)
cmd/tonelab-cli     terminal app
cmd/tonelab-mcp     MCP server
cmd/tonelab-eval    eval runner with record and replay
frontend/src        desktop app UI (Wails v3, React)
```

## Other DAWs

Tonelab supports FL Studio on macOS only. The DAW layer isn't tied to FL, though. A backend for another DAW implements the same `daw.Client` interface in `internal/daw`, registers itself, and has to pass the same contract tests the FL backend and the fake pass. Nothing above that layer would need to change. [CONTRIBUTING.md](CONTRIBUTING.md) has the rules.

Tonelab is MIT-licensed. You need your own licensed copy of FL Studio to run it. See [CONTRIBUTING.md](CONTRIBUTING.md).
