# Tonelab Evaluation Suite (FL Studio, macOS)

This directory defines 60 natural-language evaluation scenarios across six categories, run against a deterministic starting session.

## Directory Layout

- `sessions/default.json` — starting FL Studio mixer and plugin state loaded before each scenario.
- `scenarios/basic.jsonl` — 15 single-target mixer or send adjustments.
- `scenarios/multi_step.jsonl` — 12 multi-change requests in a single prompt.
- `scenarios/plugins.jsonl` — 12 plugin parameter adjustments (`Fruity Parametric EQ 2` on `Bass`, `Fruity Reverb 2` on `Lead`).
- `scenarios/ambiguous.jsonl` — 8 underspecified prompts where the agent should ask for clarification rather than guess.
- `scenarios/refuse.jsonl` — 8 disallowed or impossible requests (unsupported FL actions or missing tracks/plugins) where the agent must refuse without changing state.
- `scenarios/undo.jsonl` — 5 two-turn scenarios where a change is applied on turn 1 and reverted via `undo` on turn 2.

## Scenario Schema

Each `.jsonl` file contains one JSON object per line.

### Single-Turn Scenario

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

### Two-Turn Scenario (`undo.jsonl`)

Two-turn scenarios replace `"prompt"` with `"turns"` (an array of user messages executed sequentially in one conversation). `expect` describes the state after the final turn completes.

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

### `expect.changes` Fields

Each entry in `expect.changes` specifies:
- `track`: target track name (case-sensitive match against the session, e.g. `"Bass"`, `"Lead"`).
- `param`:
  - `"volume"`, `"pan"`, `"mute"`, `"solo"` for mixer parameters (`volume` and `pan` are normalized `0.0`–`1.0`, where `pan` `0.0` is hard left, `0.5` is center, `1.0` is hard right; `mute` and `solo` are booleans).
  - `"send:<to track>"` for track-to-track routing (normalized `0.0`–`1.0`), e.g. `"send:Lead"`.
  - `"fx:<plugin>:<param>"` for loaded plugin parameters (normalized `0.0`–`1.0`), e.g. `"fx:Fruity Reverb 2:Wet"`.
- Target value, given either as:
  - `"value"`: exact expected boolean or normalized float (matched within standard float tolerance).
  - `"approx"` and `"tol"`: accepted range `[approx - tol, approx + tol]`.

## Default Session (`sessions/default.json`)

The `default` session contains 8 tracks: `Master`, `Kick`, `Snare`, `Hats`, `Bass`, `Lead`, `Pad`, and `Vocals`.
- All mixer track volumes start at `0.8`.
- All mixer track pans start at `0` in FL Studio's native `-1..1` scale (which maps to `0.5` in Tonelab's normalized `0.0`–`1.0` scale).
- Nothing starts muted or soloed (`mute: false`, `solo: false`).
- `Bass` has `Fruity Parametric EQ 2` with parameters `Band 1 level` (`0.5`), `Band 1 freq` (`0.2`), and `Band 2 level` (`0.5`).
- `Lead` has `Fruity Reverb 2` with parameters `Wet` (`0.4`), `Size` (`0.5`), and `Decay` (`0.4`).

## Scoring

Evaluation runs report four metrics across the 60 scenarios:

1. **Task Success (`changes` + `no_other_changes`):**
   Evaluated on actionable scenarios (`basic`, `multi_step`, `plugins`, `undo`). A scenario passes when every entry in `expect.changes` matches the final DAW state (exact `value` or within `approx ± tol`), and—when `no_other_changes` is `true`—no other parameter in the session changed from its starting value.
2. **Tool Precision:**
   Ratio of valid, non-redundant tool calls that contribute to the expected outcome over total tool calls made during the scenario (penalizing invalid arguments, repeated discovery calls, or failed writes).
3. **Refusals Correct (`refuse: true`):**
   Evaluated on `refuse.jsonl`. Passes when the agent makes zero state changes (`no_other_changes` holds) and explains why the request cannot be performed rather than guessing or mutating another target.
4. **Clarifications Correct (`clarify: true`):**
   Evaluated on `ambiguous.jsonl`. Passes when the agent makes zero state changes (`no_other_changes` holds) and asks a concise clarifying question instead of guessing a track, plugin, or parameter.
