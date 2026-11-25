# Agent evaluation

Run from the repository root with `OPENAI_API_KEY` set:

```
go run ./cmd/tonelab-eval --model gpt-4.1-nano --runs 1 --cache on --out eval-results.json
python3 scripts/eval_report.py eval-results.json other-results.json
```

`--only` filters by category. `--limit` selects the first scenarios in sorted file order for smoke testing. `--thresholds eval/thresholds.json` exits nonzero if total success is below the threshold. `OPENAI_BASE_URL` can select an OpenAI-compatible endpoint. Output includes JSON with individual results and a Markdown table next to it. Prices default to gpt-4.1-nano USD per million tokens; supply `--input-rate`, `--cached-rate`, and `--output-rate` for other models. Costs depend on reported usage and are estimates. Cache-off adds a unique system prompt prefix per scenario to prevent prefix reuse; actual cached token counts remain in the report.

Each JSONL record has an `id`, `category`, `prompt` or ordered `turns`, a session filename, and `expect`. Sessions in `eval/sessions` have `values` entries with numeric `track`, `param` (`volume` or `mute`), and `value`. The fake has Guitar and Vocals tracks and the same capabilities as `dawtest.Fake`. `expect.changes` entries use `value` for exact matches or `approx` and `tol` for numeric tolerance. `no_other_changes` checks all initialized and written track values. `needed_calls` is the multiset of tool names expected for precision; extra or failed calls count in the denominator. Confirmed fraction counts agent-reported changes with a read-back. Refusal and clarification checks use simple text markers in the last response and should be reviewed alongside individual results; they are only scored when expected. Success requires the expected final values, no unexpected changes when requested, no agent errors, and any requested refusal or clarification. Latency percentiles use the nearest-rank method. Empty metric denominators are null. Scenario execution is sequential and repeated runs start from a fresh session.
