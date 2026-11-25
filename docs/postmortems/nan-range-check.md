# Postmortem: NaN Passed Every Range Check

## What Happened

During a garbage-value audit of Tonelab's parameter validation, `NaN` (sent as `"NaN"`, `"NaN%"`, or a raw `float64` `math.NaN()`) was found to pass standard range checks of the form:

```go
if value < 0 || value > 1 {
    return ErrValueOutOfRange
}
```

In Go, `strconv.ParseFloat` accepts `"NaN"` and `"Inf"` as valid `float64` values. Under IEEE 754 floating-point semantics, every ordered comparison (`<`, `<=`, `>`, `>=`, `==`) against `NaN` evaluates to `false`. As a result, `NaN < 0 || NaN > 1` evaluated to `false`, allowing `NaN` to slip past range validation and reach the DAW layer untouched—or survive a read-back check.

## Why Tests Missed It

Initial unit tests covered:
- Valid normalized values (`0`, `0.5`, `1`, `"50%"`, `" 0.5 "`).
- Finite out-of-range numbers (`-0.1`, `-50`, `1.5`, `1000.1`, `1e308`).
- Unconvertible strings and non-numeric types (`"-6dB"`, `"440Hz"`, `"loud"`, `"half"`, `true`, `""`, `null`).

Because all numeric boundary test cases used finite numbers, the `value < 0 || value > 1` check appeared complete while leaving IEEE 754 non-finite values (`NaN`, `+Inf`, `-Inf`) untested.

## The Fix in Both Layers

Non-finite values were blocked at both the agent tool boundary and the DAW backend boundary:

1. **Agent coercion layer (`internal/agent/tools.go`, `asNumber`):**
   - After `strconv.ParseFloat` on both plain numbers and `"%"`-suffixed strings, `asNumber` explicitly rejects `math.IsNaN(parsed) || math.IsInf(parsed, 0)` and returns `(0, false)`, producing an `invalid_arguments` refusal instead of forwarding the value.
   - Regression cases (`"NaN"`, `"Inf"`, `"-Inf"`, `"Infinity"`, `"NaN%"`) were added to `TestValueRepresentationPolicy` in `internal/agent/tools_test.go`.

2. **DAW backend layer (`internal/daw/`):**
   - `validateNormalized` explicitly rejects `math.IsNaN(value) || math.IsInf(value, 0)` with `ErrValueOutOfRange` before any command is sent to FL Studio (`SetTrackVolume`, `SetTrackPan`, `SetTrackSendVolume`, `SetFXParam`).
   - On read-back in `internal/daw/flstudio.go` (`ConfirmFXParam`), a reply containing `math.IsNaN(value)` is rejected with `ErrValueUnknown` so a malformed reply can never be reported as a confirmed value.

## The Lesson

- **Never rely on `v < min || v > max` to validate floating-point inputs.** Either guard with `math.IsNaN(v) || math.IsInf(v, 0)` first, or write the positive inclusion test `!(v >= min && v <= max)` so `NaN` fails by default.
- **Test IEEE 754 special values explicitly.** Any parser or schema boundary handling floats (`ParseFloat`, JSON numbers, percentages) needs `"NaN"`, `"Inf"`, `"-Inf"`, and `"NaN%"` in its policy test table.
- **Enforce invariants at every boundary.** LLM tool arguments are untrusted input, and DAW replies are external I/O; validating at both the agent layer and the DAW layer ensures neither can pass garbage to the other.
