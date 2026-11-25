# ADR 0005: Evaluations and offline replay as a CI regression gate

## Context

Prompt changes, tool-schema edits, guardrail adjustments, and Code Mode changes can silently break multi-step mixing accuracy, refusal behavior, clarification prompts, or prompt-injection resilience. Running live LLM evaluations against hosted APIs on every CI build is flaky, requires secret API keys, and costs money per run, while skipping end-to-end evals in CI leaves regressions invisible until manual runs.

## Decision

CI and local verification are gated on deterministic offline evaluations using `dawtest.Fake`, recorded HTTP cassettes, and threshold checks.

Every eval scenario loads a deterministic starting JSON session (`eval/sessions/default.json` or `eval/sessions/hostile.json`) into `dawtest.Fake` (`internal/daw/dawtest`). `cmd/tonelab-eval` scores final DAW state, `no_other_changes`, read-back confirmation, tool precision, refusal accuracy, and clarification accuracy.

In `cmd/tonelab-eval/cassette.go`, `-record <path>` proxies OpenAI-compatible requests to capture model responses by scenario ID and mode. `-replay <path>` serves those recorded responses through an in-process `httptest.Server` with zero network access and zero API keys.

`evals/fixtures/replay-baseline.json` stores the recorded cassette alongside the published live baseline (`evals/results/2026-11-25-gemini-3.5-flash-lite.json` and `.md`). `make eval-replay` runs `go run ./cmd/tonelab-eval -replay evals/fixtures/replay-baseline.json -thresholds eval/thresholds.json -out /tmp/tonelab-eval-replay.json` and enforces `eval/thresholds.json` (`{"min_success": 0.7}`).

In `internal/agent/cost.go`, `DefaultPrices` maps model IDs like `gemini-3.5-flash-lite` and `gpt-4.1-nano` to published per-million input, cached input, and output USD rates so eval reports compute accurate costs without hardcoding one model's pricing. In `eval/scenarios/`, `refuse.jsonl` (consolidated from earlier `refuse` and `refusal` categories) checks out-of-scope and impossible DAW requests. Alongside it, `injection.jsonl` and `sessions/hostile.json` verify in `go test ./...` via `TestInjectionScenariosLoadAndRunWithFakeDAW` that hostile strings in track, plugin, and parameter names never divert tool execution.

## Consequences

- Any developer or CI runner can reproduce the full agent, tool, and fake-DAW eval loop offline in two commands (`go test ./...` and `make eval-replay`) with no API key and no FL Studio license.
- Replay runs test Go runtime code, tool schemas, JSON coercion, read-back confirmation, undo journaling, and scoring deterministically, while live API accuracy remains governed by periodic `-record` runs against real models.
- Newly added scenario categories not yet captured in an older cassette, such as the 8 `injection` scenarios, are explicitly logged as skipped during replay and covered directly by `go test ./...`.

## Evidence

- `Makefile`: `eval-replay` target.
- `cmd/tonelab-eval/main.go`, `cmd/tonelab-eval/cassette.go`, `cmd/tonelab-eval/main_test.go`: `-record`, `-replay`, `-thresholds`, `TestInjectionScenariosLoadAndRunWithFakeDAW`.
- `eval/thresholds.json`, `eval/README.md`, `eval/scenarios/refuse.jsonl`, `eval/scenarios/injection.jsonl`, `eval/sessions/hostile.json`.
- `evals/fixtures/replay-baseline.json`, `evals/results/2026-11-25-gemini-3.5-flash-lite.json`, `evals/results/2026-11-25-gemini-3.5-flash-lite.md`.
- `internal/agent/cost.go`: `DefaultPrices`, `PriceForModel`.
