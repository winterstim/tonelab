# Postmortem: NaN passed every range check

## What happened

During a garbage-value audit of Tonelab's parameter validation, `NaN` (sent as `"NaN"`, `"NaN%"`, or a raw `float64` `math.NaN()`) was found to pass standard range checks of the form:

```go
if value < 0 || value > 1 {
    return ErrValueOutOfRange
}
```

In Go, `strconv.ParseFloat` accepts `"NaN"` and `"Inf"` as valid `float64` values. Under IEEE 754 floating-point semantics, every ordered comparison (`<`, `<=`, `>`, `>=`, `==`) against `NaN` evaluates to `false`. `NaN < 0 || NaN > 1` evaluated to `false`, so `NaN` slipped past range validation to reach the DAW layer untouched and could also survive a read-back check.

## Why tests missed it

Initial unit tests covered:
- Valid normalized values (`0`, `0.5`, `1`, `"50%"`, `" 0.5 "`).
- Finite out-of-range numbers (`-0.1`, `-50`, `1.5`, `1000.1`, `1e308`).
- Unconvertible strings and non-numeric types (`"-6dB"`, `"440Hz"`, `"loud"`, `"half"`, `true`, `""`, `null`).

Because all numeric boundary test cases used finite numbers, `value < 0 || value > 1` appeared complete and left IEEE 754 non-finite values (`NaN`, `+Inf`, `-Inf`) untested.

## The fix in both layers

Non-finite values were blocked at both the agent tool boundary and the DAW backend boundary.

In the agent coercion layer (`internal/agent/tools.go`, `asNumber`), after `strconv.ParseFloat` on both plain numbers and `"%"`-suffixed strings, `asNumber` explicitly rejects `math.IsNaN(parsed) || math.IsInf(parsed, 0)`. It returns `(0, false)` and triggers an `invalid_arguments` refusal. Regression cases (`"NaN"`, `"Inf"`, `"-Inf"`, `"Infinity"`, `"NaN%"`) were added to `TestValueRepresentationPolicy` in `internal/agent/tools_test.go`.

In the DAW backend layer under `internal/daw/`, `validateNormalized` explicitly rejects `math.IsNaN(value) || math.IsInf(value, 0)` with `ErrValueOutOfRange` before any command is sent to FL Studio by `SetTrackVolume`, `SetTrackPan`, `SetTrackSendVolume`, or `SetFXParam`. On read-back in `internal/daw/flstudio.go`, `ConfirmFXParam` rejects a reply containing `math.IsNaN(value)` with `ErrValueUnknown` so a malformed reply can never be reported as a confirmed value.

## The lesson

Do not rely on `v < min || v > max` to validate floating-point inputs. Guard with `math.IsNaN(v) || math.IsInf(v, 0)` first, or write the positive inclusion test `!(v >= min && v <= max)` so `NaN` fails by default.

Any parser or schema boundary handling floats (`ParseFloat`, JSON numbers, percentages) needs `"NaN"`, `"Inf"`, `"-Inf"`, and `"NaN%"` in its policy test table. LLM tool arguments are untrusted input and DAW replies are external I/O, so validating at both the agent layer and the DAW layer keeps neither from passing garbage to the other.
