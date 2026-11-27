package agent

import (
	"github.com/winterstim/tonelab/internal/daw"
)

// MCPDefinitions returns the canonical DAW tool catalog shared by the MCP
// server and the Code Mode JavaScript sandbox.
func (t *Tools) MCPDefinitions() []Tool {
	trackProp := map[string]any{"type": "integer", "minimum": 1}

	var definitions []Tool
	if _, ok := t.daw.(lister); ok {
		definitions = append(definitions, Tool{
			Name:        "list_tracks",
			Description: "List the project's tracks by number and name.",
			Effect:      Reads,
			ReturnType:  "Array<{ number: number; name: string }>",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		})
	}

	definitions = append(definitions, mixerDefinitions(trackProp)...)

	if _, ok := t.daw.(fxer); ok {
		definitions = append(definitions, pluginDefinitions(trackProp)...)
	}
	definitions = append(definitions, t.extendedDefinitions()...)
	if _, err := daw.FindParameter(t.daw, "send"); err == nil {
		definitions = append(definitions, sendDefinitions()...)
	}

	definitions = append(definitions,
		Tool{
			Name:        "transport_state",
			Description: "Read playback state, normalized song position, loop mode, recording, tempo BPM, metronome, and precount.",
			Effect:      Reads,
			ReturnType:  "{ playing: boolean; position: number; loop_mode?: string; recording?: boolean; tempo_bpm?: number; metronome?: boolean; precount?: boolean }",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		Tool{
			Name:        "play",
			Description: "Ask FL Studio to play.",
			Effect:      Changes,
			ReturnType:  "{ requested: string; confirmed: boolean; state?: { playing: boolean; position: number }; note?: string }",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		Tool{
			Name:        "stop",
			Description: "Ask FL Studio to stop.",
			Effect:      Changes,
			ReturnType:  "{ requested: string; confirmed: boolean; state?: { playing: boolean; position: number }; note?: string }",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
	)

	if _, ok := t.daw.(reverser); ok {
		definitions = append(definitions, Tool{
			Name:        "undo",
			Description: "Reverse your last request as a whole. One call undoes every change that request made; call it again only to go back one more request.",
			Effect:      Reverts,
			ReturnType:  "{ restored?: Array<{ track: number; param: string; value: any }>; confirmed?: boolean; requested?: string; note?: string }",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		})
	}
	for i := range definitions {
		d := &definitions[i]
		if d.Name != "list_tracks" && d.Name != "list_plugin_params" {
			continue
		}
		d.Description += " Use limit and cursor to read a page. Continue with the returned next_cursor."
		d.ReturnType += " | { items: Array<{ number: number; name: string }>; next_cursor?: number }"
		props := d.InputSchema["properties"].(map[string]any)
		props["limit"] = map[string]any{"type": "integer", "minimum": 1, "maximum": 1000}
		props["cursor"] = map[string]any{"type": "integer", "minimum": 0}
	}
	return definitions
}

func (t *Tools) extendedDefinitions() []Tool {
	var definitions []Tool
	if _, ok := t.daw.(daw.ChannelClient); ok {
		definitions = append(definitions, channelDefinitions()...)
	}
	if _, ok := t.daw.(daw.PatternClient); ok {
		definitions = append(definitions, patternDefinitions()...)
	}
	if _, ok := t.daw.(daw.PlaylistClient); ok {
		definitions = append(definitions, playlistDefinitions()...)
	}
	_, hasMarker := t.daw.(daw.MarkerClient)
	_, hasTrPos := t.daw.(daw.TransportPositionClient)
	if hasMarker || hasTrPos {
		definitions = append(definitions, markerTransportDefinitions(hasMarker, hasTrPos)...)
	}
	if _, ok := t.daw.(daw.MixerExtraClient); ok {
		definitions = append(definitions, mixerExtraDefinitions(map[string]any{"type": "integer", "minimum": 1})...)
	}
	if _, ok := t.daw.(daw.PluginControlClient); ok {
		definitions = append(definitions, pluginControlDefinitions(map[string]any{"type": "integer", "minimum": 1})...)
	}
	if _, ok := t.daw.(daw.WindowClient); ok {
		definitions = append(definitions, windowDefinitions()...)
	}
	return definitions
}

func normalizeHexColorArg(raw *string) (string, *Result) {
	if raw == nil {
		res := invalidArguments("color (#RRGGBB) is required.")
		return "", &res
	}
	bgr, err := daw.ParseHexColor(*raw)
	if err != nil {
		res := invalidArguments(err.Error())
		return "", &res
	}
	return daw.FormatHexColor(bgr), nil
}

func mixerDefinitions(trackProp map[string]any) []Tool {
	paramEnum := []string{"volume", "pan", "mute", "solo"}
	return []Tool{
		{
			Name:        "get_param",
			Description: "Read mixer volume, pan, mute or solo.",
			Effect:      Reads,
			ReturnType:  "number | boolean | { value: number; db: number; db_estimated?: boolean }",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"track_id":   trackProp,
					"param_name": map[string]any{"type": "string", "enum": paramEnum},
				},
				"required": []string{"track_id", "param_name"},
			},
		},
		{
			Name:        "set_param",
			Effect:      Changes,
			Description: "Set volume using value (0 to 1) or db (-100 to +5.6). For decibels pass db directly. FL uses a nonlinear fader, so do not convert decibels yourself. Set pan using value (0 to 1, center 0.5) or percent (-100 to +100, center 0). Mute and solo use booleans.",
			ReturnType:  "{ track: number; param: string; requested: number | boolean; confirmed: boolean; confirmed_value?: number | boolean; read_back?: { value: number; db: number; db_estimated?: boolean }; note?: string }",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"track_id":   trackProp,
					"param_name": map[string]any{"type": "string", "enum": paramEnum},
					"value": map[string]any{
						"type":        []string{"number", "boolean"},
						"minimum":     0,
						"maximum":     1,
						"description": "0.0 to 1.0, or true/false for on-off.",
					},
					"db": map[string]any{
						"type":        "number",
						"minimum":     -100,
						"maximum":     5.6,
						"description": "Volume in dB",
					},
					"percent": map[string]any{
						"type":        "number",
						"minimum":     -100,
						"maximum":     100,
						"description": "Pan percentage, negative is left",
					},
				},
				"required": []string{"track_id", "param_name"},
				"oneOf": []map[string]any{
					{"required": []string{"value"}},
					{"required": []string{"db"}},
					{"required": []string{"percent"}},
				},
			},
		},
	}
}

func pluginDefinitions(trackProp map[string]any) []Tool {
	fxProp := map[string]any{"type": "integer", "minimum": 1}
	return []Tool{
		{
			Name:        "list_fx",
			Description: "List effects by number and name. Use list_plugin_params to list their parameters.",
			Effect:      Reads,
			ReturnType:  "{ fx: Array<{ fx_id: number; name: string; param_count: number }>; note?: string }",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"track_id": trackProp},
				"required":   []string{"track_id"},
			},
		},
		{
			Name:        "list_plugin_params",
			Description: "List the named parameters of a plugin.",
			Effect:      Reads,
			ReturnType:  `Array<{ number: number; name: string; kind?: string; steps?: number }>`,
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"track_id": trackProp, "fx_id": fxProp},
				"required":   []string{"track_id", "fx_id"},
			},
		},
		{
			Name:        "get_plugin_param",
			Description: "Read a plugin parameter by exact name. Returns a normalized value.",
			Effect:      Reads,
			ReturnType:  "number",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"track_id": trackProp,
					"fx_id":    fxProp,
					"name":     map[string]any{"type": "string", "minLength": 1},
				},
				"required": []string{"track_id", "fx_id", "name"},
			},
		},
		{
			Name:        "set_plugin_param",
			Description: "Set a plugin parameter by exact name to a normalized value from 0 to 1. \"Set Size to half\" or \"Decay to 70%\" names the target value (0.5, 0.7), not a fraction of the current one.",
			Effect:      Changes,
			ReturnType:  "{ track: number; fx_id: number; fx_name: string; param_id: number; name: string; requested: number; confirmed: boolean; confirmed_value?: number; note?: string }",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"track_id": trackProp,
					"fx_id":    fxProp,
					"name":     map[string]any{"type": "string", "minLength": 1},
					"value":    map[string]any{"type": "number", "minimum": 0, "maximum": 1},
				},
				"required": []string{"track_id", "fx_id", "name", "value"},
			},
		},
	}
}
