package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/winterstim/tonelab/internal/daw"
)

// asBool reads a switch from what models actually send. Observed live: asked
// to mute a track, a model sent "true" and then 1, and each refusal cost a
// full retry against a slow model while the user waited.
//
// The set is deliberately closed. Anything outside it is the model being wrong
// rather than informal, and it needs to hear that.
func asBool(value any) (bool, bool) {
	switch typed := value.(type) {
	case bool:
		return typed, true
	case float64:
		if typed == 0 || typed == 1 {
			return typed == 1, true
		}
	case string:
		word := strings.ToLower(strings.TrimSpace(typed))
		for _, yes := range spelledTrue {
			if word == yes {
				return true, true
			}
		}
		for _, no := range spelledFalse {
			if word == no {
				return false, true
			}
		}
	}
	return false, false
}

// asNumber accepts a JSON number, or a string holding nothing but a number.
// Observed live: a model answered a schema saying "number" with "0.5", getting
// the command entirely right and the type wrong. Leniency stops at ambiguity,
// so "loud" and "-6dB" are still refusals rather than guesses.
func asNumber(value any) (float64, bool) {
	switch typed := value.(type) {
	case float64:
		return typed, true
	case string:
		text := strings.TrimSpace(typed)

		// A percentage is unambiguous against a 0.0 to 1.0 contract, and it
		// is a natural way to write "half". A unit such as dB or Hz is not:
		// converting it needs the DAW's own curve, which this layer does not
		// have and must not guess at.
		if percent := strings.TrimSuffix(text, "%"); percent != text {
			parsed, err := strconv.ParseFloat(strings.TrimSpace(percent), 64)
			if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) {
				return 0, false
			}
			return parsed / 100, true
		}

		parsed, err := strconv.ParseFloat(text, 64)
		if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) {
			// ParseFloat accepts "NaN" and "Inf", which name no value a user
			// asked for, and NaN in particular survives every range check
			// because comparisons against it are false.
			return 0, false
		}
		return parsed, true
	}
	return 0, false
}

func asTrack(value any) (int, bool) {
	number, ok := asNumber(value)
	if !ok || number != float64(int(number)) {
		return 0, false
	}
	return int(number), true
}

// getParam asks the DAW and waits for the reply. A DAW that only announces
// changes may never have mentioned the value, and the reply travels back
// asynchronously, so an immediate read would find an empty cache.
func (t *Tools) getParam(args json.RawMessage) Result {
	var decoded getArgs
	if err := json.Unmarshal(args, &decoded); err != nil {
		return invalidArguments(err.Error())
	}
	if decoded.TrackID == nil || decoded.ParamName == nil {
		return invalidArguments("track_id and param_name are both required.")
	}
	track, ok := asTrack(decoded.TrackID)
	if !ok {
		return invalidArguments("track_id must be a whole number, counting from 1.")
	}

	source, ok := t.daw.(reader)
	if !ok {
		return failure("not_supported", "This DAW backend cannot read values back.")
	}

	value, err := source.ReadParam(track, *decoded.ParamName, readTimeout)
	if err != nil {
		return t.domainFailureFor(*decoded.ParamName, err)
	}
	return Result{Value: value}
}

func (t *Tools) setParam(ctx context.Context, args json.RawMessage) Result {
	var decoded setArgs
	if err := json.Unmarshal(args, &decoded); err != nil {
		return invalidArguments(err.Error())
	}
	if decoded.TrackID == nil || decoded.ParamName == nil || decoded.Value == nil {
		return invalidArguments("track_id, param_name and value are all required.")
	}
	track, ok := asTrack(decoded.TrackID)
	if !ok {
		return invalidArguments("track_id must be a whole number, counting from 1.")
	}

	// Coerced against the kind this particular parameter takes, so a refusal
	// can say what was wanted. A model reading "value must be a number or
	// true/false" has to guess which, and each guess is another slow round
	// trip against the DAW's user.
	value, refused := t.coerce(*decoded.ParamName, decoded.Value)
	if refused != nil {
		return *refused
	}
	if _, err := daw.FindParameter(t.daw, *decoded.ParamName); errors.Is(err, daw.ErrUnknownParam) {
		return t.domainFailureFor(*decoded.ParamName, err)
	}
	if errRes := t.guardUnnamedTrack(ctx, track); errRes != nil {
		return *errRes
	}

	if t.dryRun {
		// Validated as far as possible without acting, so a preview shows a
		// command that would fail as failing rather than as planned.
		if _, err := daw.FindParameter(t.daw, *decoded.ParamName); err != nil {
			return t.domainFailureFor(*decoded.ParamName, err)
		}
		return Result{Value: Planned{
			Description: fmt.Sprintf("set track %d %s to %v", track, *decoded.ParamName, value),
		}}
	}

	return t.applyTrackParameter(ctx, track, *decoded.ParamName, value, decoded.DB)
}

func (t *Tools) applyTrackParameter(ctx context.Context, track int, name string, value any, db *float64) Result {
	var old any
	var readErr error
	if source, ok := t.daw.(reader); ok {
		old, readErr = source.ReadParam(track, name, readTimeout)
	}
	hasPrior := readErr == nil && old != nil
	if _, inScript := ctx.Value(atomicScriptKey{}).(bool); inScript && !hasPrior {
		return failure("value_unknown", "Could not read the previous value for script rollback.")
	}
	var writeErr error
	if db != nil && name == "volume" {
		if !hasPrior {
			return failure("value_unknown", "Could not read the prior fader position before setting volume in dB.")
		}
		position, wrote, err := daw.SetVolumeDB(t.daw, track, *db)
		if !wrote && err != nil {
			return t.domainFailureFor(name, err)
		}
		value, writeErr = position, err
	} else if err := t.daw.SetParam(track, name, value); err != nil {
		return t.domainFailureFor(name, err)
	}

	if hasPrior && old != value {
		t.journalTrackWrite(ctx, track, name, old)
	}

	// Confirmed rather than assumed. The command left over a socket that
	// guarantees nothing, and the model reports to a user on the strength of
	// what we return here, so "sent" and "done" must not be the same word.
	applied := t.confirm(ctx, track, name, value)
	if writeErr != nil {
		applied.Confirmed = nil
		applied.Note = writeErr.Error()
	}
	return Result{Value: applied}
}

func (t *Tools) journalTrackWrite(ctx context.Context, track int, name string, old any) {
	t.recordWrite(ctx, undoEntry{Track: track, Param: name, Value: old, restore: func(ctx context.Context) bool {
		if err := t.daw.SetParam(track, name, old); err != nil {
			return false
		}
		return t.confirm(ctx, track, name, old).Confirmed == old
	}})
}

// domainFailureFor maps the DAW layer's sentinels onto codes, each a different
// recovery for the agent. An unknown name gets the list of names that exist:
// a refusal that names the alternatives turns a lost turn into a corrected one.
func (t *Tools) domainFailureFor(name string, err error) Result {
	if errors.Is(err, daw.ErrUnknownParam) {
		return failure("param_not_found", fmt.Sprintf(
			"This DAW has no parameter called %s. It has: %s.", quoteDAWData(name), t.parameterNames()))
	}
	return domainFailure(err)
}

func domainFailure(err error) Result {
	switch {
	case errors.Is(err, daw.ErrUnknownParam):
		return failure("param_not_found", "This DAW has no parameter by that name.")
	case errors.Is(err, daw.ErrInvalidTrack):
		return failure("invalid_track", "Track numbers start at 1.")
	case errors.Is(err, daw.ErrInvalidSend):
		return failure("invalid_send", "Send numbers start at 1.")
	case errors.Is(err, daw.ErrValueOutOfRange):
		return failure("value_out_of_range", "Values must be between 0.0 and 1.0.")
	case errors.Is(err, daw.ErrParamKind):
		return failure("invalid_value_type", "That parameter takes a different kind of value.")
	case errors.Is(err, daw.ErrNotReadable):
		return failure("param_not_readable", "This DAW does not report that parameter's value.")
	case errors.Is(err, daw.ErrValueUnknown):
		// Silence from a DAW that reports only changes is also what a
		// track that does not exist sounds like, so the model is pointed
		// at the one tool that can tell the two apart.
		return failure("value_unknown", "The DAW has not reported that value: "+err.Error())
	default:
		return failure("daw_command_failed", "The DAW did not accept the command: "+err.Error())
	}
}

func invalidArguments(detail string) Result {
	return failure("invalid_arguments", "The call did not match the tool's schema: "+detail)
}

func failure(code, message string) Result {
	return Result{Error: &Error{Code: code, Message: message}}
}
