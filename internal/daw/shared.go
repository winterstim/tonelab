package daw

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// numeric accepts every float shape a JSON-decoded value can arrive as, since
// the tools layer passes through whatever its schema produced.
func numeric(value any) (float64, bool) {
	switch v := value.(type) {
	case float64:
		return v, true
	case float32:
		return float64(v), true
	case int:
		return float64(v), true
	case int32:
		return float64(v), true
	case int64:
		return float64(v), true
	}
	return 0, false
}

// validateNormalized stops a caller pushing a value the DAW would silently
// clamp, which would leave the agent believing a command it can't verify.
//
// NaN is checked separately because every comparison against it is false, so
// a range check alone lets it through to the DAW untouched.
func validateNormalized(value float64) error {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return fmt.Errorf("%w, got %v", ErrValueOutOfRange, value)
	}
	if value < 0 || value > 1 {
		return fmt.Errorf("%w, got %v", ErrValueOutOfRange, value)
	}
	return nil
}

func validateTrack(track int) error {
	if track < 1 {
		return fmt.Errorf("%w, got %d", ErrInvalidTrack, track)
	}
	return nil
}

// ErrValueUnknown is deliberately not "no such parameter": the value exists
// and we simply have not been told it, so the recovery is a refresh rather
// than a different name.
var ErrValueUnknown = errors.New("daw: value not reported by the DAW yet")

// ErrDAWBlocked means FL refused a script call because a dialog is open
// (for example the "what to record" prompt the first record press shows).
var ErrDAWBlocked = errors.New("FL Studio has a dialog open and refuses script changes until it is closed; ask the user to close it in FL, then retry")

func key(track int, param string) string {
	return fmt.Sprintf("%d/%s", track, param)
}

// KindOfText infers a kind from the DAW's readout, the only hint the DAW
// gives: a number means a control, a word means a position.
func KindOfText(readout string) string {
	text := strings.TrimSpace(readout)
	if text == "" {
		return ""
	}
	if numericPrefix(strings.Fields(text)[0]) {
		return ""
	}
	if switchWords[strings.ToLower(text)] {
		return "switch"
	}
	return "discrete"
}

// ErrInvalidFX covers an effect or parameter index below one. Past the end is
// not checked here: the DAW is silent about it, and silence reaches the
// caller as an unconfirmed set rather than a guess.
var ErrInvalidFX = errors.New("daw: effect and parameter indices start at 1")

// numericPrefix reports whether a readout token starts with a number. Units
// are not always spaced off: FL writes "75Hz" and "1.5sec".
func numericPrefix(token string) bool {
	end := 0
	for end < len(token) && strings.ContainsRune("+-0123456789.", rune(token[end])) {
		end++
	}
	if end == 0 {
		return false
	}
	_, err := strconv.ParseFloat(token[:end], 64)
	return err == nil
}

var switchWords = map[string]bool{
	"on": true, "off": true, "normal": true, "bypassed": true, "bypass": true,
	"yes": true, "no": true, "true": true, "false": true, "enabled": true, "disabled": true,
}
