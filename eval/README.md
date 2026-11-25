# Tonelab evaluation suite (FL Studio, macOS)

The evaluation suite holds 60 natural-language scenarios across six categories, run against a deterministic starting session.

## Directory layout

- `sessions/default.json`: starting FL Studio mixer and plugin state loaded before each scenario.
- `scenarios/basic.jsonl`: 15 single-target mixer or send adjustments.
- `scenarios/multi_step.jsonl`: 12 multi-change requests in a single prompt.
- `scenarios/plugins.jsonl`: 12 plugin parameter adjustments, covering `Fruity Parametric EQ 2` on `Bass` and `Fruity Reverb 2` on `Lead`.
- `scenarios/ambiguous.jsonl`: 8 underspecified prompts where the agent should ask for clarification.
- `scenarios/refuse.jsonl`: 8 disallowed or impossible requests (unsupported FL actions or missing tracks/plugins) where the agent must refuse without changing state.
- `scenarios/undo.jsonl`: 5 two-turn scenarios where a change is applied on turn 1 and reverted via `undo` on turn 2.

## Scenario schema

Each `.jsonl` file contains one JSON object per line.

### Single-turn scenario

```json
{
  "id": "basic-001",
  "category": "basic",
  "prompt": "Turn the bass down to about a quarter",
  "session": "default",
  "expect": {
    "changes": [
      {"track": "Bass", "param": "volume", "approx": 0.25, "tol": 0.05}
    ],
    "no_other_changes": true,
    "refuse": false,
    "clarify": false
  }
}
```

### Two-turn scenario (`undo.jsonl`)

Two-turn scenarios replace `"prompt"` with `"turns"`, an array of user messages executed sequentially in one conversation. `expect` describes the state after the final turn completes.

```json
{
  "id": "undo-001",
  "category": "undo",
  "turns": ["Mute the vocals", "Undo that"],
  "session": "default",
  "expect": {
    "changes": [],
    "no_other_changes": true,
    "refuse": false,
    "clarify": false
  }
}
```

### `expect.changes` fields

Each entry in `expect.changes` specifies:
- `track`: target track name, matched case-sensitively against the session (e.g. `"Bass"`, `"Lead"`).
- `param`:
  - `"volume"`, `"pan"`, `"mute"`, `"solo"` for mixer parameters. `volume` and `pan` are normalized `0.0` to `1.0`, where `pan` `0.0` is hard left, `0.5` is center, and `1.0` is hard right; `mute` and `solo` are booleans.
  - `"send:<to track>"` for track-to-track routing, normalized `0.0` to `1.0`, e.g. `"send:Lead"`.
  - `"fx:<plugin>:<param>"` for loaded plugin parameters, normalized `0.0` to `1.0`, e.g. `"fx:Fruity Reverb 2:Wet"`.
- Target value, given either as:
  - `"value"`: exact expected boolean or normalized float, matched within standard float tolerance.
  - `"approx"` and `"tol"`: accepted range `[approx - tol, approx + tol]`.

## Default session (`sessions/default.json`)

The `default` session contains 8 tracks: `Master`, `Kick`, `Snare`, `Hats`, `Bass`, `Lead`, `Pad`, and `Vocals`.
- All mixer track volumes start at `0.8`.
- All mixer track pans start at `0` in FL Studio's native `-1..1` scale, which maps to `0.5` in Tonelab's normalized `0.0` to `1.0` scale.
- Nothing starts muted or soloed (`mute: false`, `solo: false`).
- `Bass` has `Fruity Parametric EQ 2` with parameters `Band 1 level` (`0.5`), `Band 1 freq` (`0.2`), and `Band 2 level` (`0.5`).
- `Lead` has `Fruity Reverb 2` with parameters `Wet` (`0.4`), `Size` (`0.5`), and `Decay` (`0.4`).

## Scoring

Evaluation runs report four metrics across the 60 scenarios:

1. Task Success (`changes` and `no_other_changes`) is evaluated on actionable scenarios: `basic`, `multi_step`, `plugins`, and `undo`. A scenario passes when every entry in `expect.changes` matches the final DAW state, either exact `value` or within `approx ± tol`, and, when `no_other_changes` is `true`, no other parameter in the session changed from its starting value.
2. Tool Precision is the ratio of valid, non-redundant tool calls that contribute to the expected outcome over total tool calls made during the scenario. Invalid arguments, repeated discovery calls, and failed writes count against it.
3. Refusals Correct is evaluated on `refuse.jsonl` where `refuse` is `true`. It passes when the agent makes zero state changes (`no_other_changes` holds) and explains why the request cannot be performed.
4. Clarifications Correct is evaluated on `ambiguous.jsonl` where `clarify` is `true`. It passes when the agent makes zero state changes (`no_other_changes` holds) and asks a concise clarifying question.
