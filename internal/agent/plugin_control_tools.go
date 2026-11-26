package agent

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/winterstim/tonelab/internal/daw"
)

type pluginControlArgs struct {
	Action  string `json:"action"`
	Track   int    `json:"track_id"`
	FX      int    `json:"fx_id"`
	Channel int    `json:"channel_id"`
}

func pluginControlDefinitions(trackProp map[string]any) []Tool {
	fxProp := map[string]any{"type": "integer", "minimum": 1}
	chProp := map[string]any{"type": "integer", "minimum": 1}
	return []Tool{
		{
			Name:        "plugin_info",
			Description: "Read plugin preset count for a mixer FX (track_id + fx_id) or channel instrument (channel_id).",
			Effect:      Reads,
			ReturnType:  `{ action: string; preset_count: number }`,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action":     map[string]any{"type": "string", "enum": []string{"presets"}},
					"track_id":   trackProp,
					"fx_id":      fxProp,
					"channel_id": chProp,
				},
				"required": []string{"action"},
			},
		},
		{
			Name:        "plugin_control",
			Description: "Step plugin presets (next_preset, prev_preset) or control plugin window visibility (show_window, hide_window for channel plugins). All actions are not undoable.",
			Effect:      Changes,
			ReturnType:  `{ action: string; confirmed: boolean; undoable: boolean; note: string }`,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action":     map[string]any{"type": "string", "enum": []string{"next_preset", "prev_preset", "show_window", "hide_window"}},
					"track_id":   trackProp,
					"fx_id":      fxProp,
					"channel_id": chProp,
				},
				"required": []string{"action"},
			},
		},
	}
}

func resolveMCPPluginTarget(v pluginControlArgs) (daw.PluginTarget, *Result) {
	hasCh := v.Channel > 0
	hasFX := v.Track > 0 || v.FX > 0
	if hasCh == hasFX {
		res := invalidArguments("Specify either channel_id or both track_id and fx_id.")
		return daw.PluginTarget{}, &res
	}
	if hasFX && (v.Track < 1 || v.FX < 1) {
		res := invalidArguments("Both track_id and fx_id >= 1 are required.")
		return daw.PluginTarget{}, &res
	}
	return daw.PluginTarget{Track: v.Track, FX: v.FX, Channel: v.Channel}, nil
}

func (t *Tools) callPluginInfo(args json.RawMessage) Result {
	source, ok := t.daw.(daw.PluginControlClient)
	if !ok {
		return failure("not_supported", "Plugin control is unavailable.")
	}
	var v pluginControlArgs
	if json.Unmarshal(args, &v) != nil || v.Action != "presets" {
		return invalidArguments("Valid action (presets) and plugin target are required.")
	}
	target, errRes := resolveMCPPluginTarget(v)
	if errRes != nil {
		return *errRes
	}
	count, err := source.PluginPresetCount(target, readTimeout)
	if err != nil {
		return failure("daw_command_failed", err.Error())
	}
	return Result{Value: map[string]any{"action": "presets", "preset_count": count}}
}

func (t *Tools) callPluginControlWrite(ctx context.Context, args json.RawMessage) Result {
	source, ok := t.daw.(daw.PluginControlClient)
	if !ok {
		return failure("not_supported", "Plugin control is unavailable.")
	}
	var v pluginControlArgs
	if json.Unmarshal(args, &v) != nil {
		return invalidArguments("Invalid plugin_control arguments.")
	}
	target, errRes := resolveMCPPluginTarget(v)
	if errRes != nil {
		return *errRes
	}
	if errRes := t.guardPluginControlTarget(ctx, v.Action, target); errRes != nil {
		return *errRes
	}
	if t.dryRun {
		return Result{Value: Planned{Description: fmt.Sprintf("%s on plugin (not undoable)", v.Action)}}
	}
	var err error
	switch v.Action {
	case "next_preset":
		err = source.StepPluginPreset(target, 1)
	case "prev_preset":
		err = source.StepPluginPreset(target, -1)
	case "show_window":
		err = source.SetPluginWindow(target, true)
	case "hide_window":
		err = source.SetPluginWindow(target, false)
	default:
		return invalidArguments("Unknown plugin_control action.")
	}
	if err != nil {
		return failure("daw_command_failed", err.Error())
	}
	return Result{Value: map[string]any{
		"action":    v.Action,
		"confirmed": true,
		"undoable":  false,
		"note":      v.Action + " cannot be reversed by Tonelab undo.",
	}}
}

func (t *Tools) guardPluginControlTarget(ctx context.Context, action string, target daw.PluginTarget) *Result {
	if action != "next_preset" && action != "prev_preset" {
		return nil
	}
	if target.Track > 0 {
		return t.guardUnnamedTrack(ctx, target.Track)
	}
	return t.guardUnnamedChannel(ctx, target.Channel)
}
