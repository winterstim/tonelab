package codemode

import (
	"strconv"
	"strings"
	"unicode"

	"github.com/winterstim/tonelab/internal/daw"
)

// MaxDAWNameRunes bounds project-supplied strings (track, plugin, parameter names)
// before they enter model context or script results.
const MaxDAWNameRunes = 64

const truncationMarker = "..."

// SanitizeDAWString strips control characters, collapses whitespace, and caps
// length to MaxDAWNameRunes with a truncation marker so DAW-supplied names
// reach the model as single-line bounded text.
func SanitizeDAWString(raw string) string {
	return sanitizeBounded(raw, MaxDAWNameRunes)
}

// QuoteDAWData sanitizes a DAW-supplied string and wraps it in quotes with
// embedded quotes and backslashes escaped so prose prompts and error messages
// present it strictly as inert data.
func QuoteDAWData(raw string) string {
	return strconv.Quote(SanitizeDAWString(raw))
}

func sanitizeBounded(raw string, maxRunes int) string {
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range raw {
		switch {
		case r == '\t' || r == '\n' || r == '\v' || r == '\f' || r == '\r' || unicode.IsSpace(r):
			b.WriteByte(' ')
		case r < 0x20 || r == 0x7f || unicode.IsControl(r):
			// Drop non-whitespace ASCII/Unicode control characters (e.g. NUL, BEL, ESC).
		default:
			b.WriteRune(r)
		}
	}
	collapsed := strings.Join(strings.Fields(b.String()), " ")
	if maxRunes <= 0 {
		return collapsed
	}
	runes := []rune(collapsed)
	if len(runes) <= maxRunes {
		return collapsed
	}
	markerRunes := len([]rune(truncationMarker))
	if maxRunes <= markerRunes {
		return string(runes[:maxRunes])
	}
	prefix := strings.TrimSpace(string(runes[:maxRunes-markerRunes]))
	return prefix + truncationMarker
}

func sanitizeToolResult(toolName string, res ToolResult) ToolResult {
	if res.Change != nil {
		ch := *res.Change
		ch.Param = sanitizeBounded(ch.Param, MaxDAWNameRunes*2+3)
		res.Change = &ch
	}
	if res.Error != nil {
		errCopy := *res.Error
		errCopy.Message = sanitizeBounded(errCopy.Message, 512)
		res.Error = &errCopy
	}
	if res.Value == nil {
		return res
	}
	switch toolName {
	case "list_tracks", "list_fx", "list_plugin_params", "find_params", "get_fx_param", "set_fx_param", "set_plugin_param", "channel_read", "channel", "pattern_read", "pattern", "playlist_read", "playlist_track", "marker_read", "marker", "mixer_read", "mixer_extra":
		res.Value = sanitizeDAWValue(res.Value)
	}
	return res
}

func sanitizeDAWValue(v any) any {
	switch typed := v.(type) {
	case []daw.Track:
		out := make([]daw.Track, len(typed))
		for i, t := range typed {
			t.Name = SanitizeDAWString(t.Name)
			out[i] = t
		}
		return out
	case []daw.FX:
		out := make([]daw.FX, len(typed))
		for i, fx := range typed {
			fx.Name = SanitizeDAWString(fx.Name)
			params := make([]daw.FXParam, len(fx.Params))
			for j, p := range fx.Params {
				p.Name = SanitizeDAWString(p.Name)
				params[j] = p
			}
			fx.Params = params
			out[i] = fx
		}
		return out
	case []daw.FXParam:
		out := make([]daw.FXParam, len(typed))
		for i, p := range typed {
			p.Name = SanitizeDAWString(p.Name)
			out[i] = p
		}
		return out
	default:
		return sanitizeNormalizedDAWNames(normalizeForJSON(v))
	}
}

func sanitizeNormalizedDAWNames(v any) any {
	switch typed := v.(type) {
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = sanitizeNormalizedDAWNames(item)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(typed))
		for k, val := range typed {
			if k == "name" || k == "fx_name" {
				if s, ok := val.(string); ok {
					out[k] = SanitizeDAWString(s)
					continue
				}
			}
			out[k] = sanitizeNormalizedDAWNames(val)
		}
		return out
	default:
		return v
	}
}
