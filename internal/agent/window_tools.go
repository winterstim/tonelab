package agent

import (
	"encoding/json"
	"fmt"

	"github.com/winterstim/tonelab/internal/daw"
)

type windowWriteArgs struct {
	Action  string `json:"action"`
	Window  string `json:"window"`
	Message string `json:"message"`
}

var windowNamesEnum = []string{"mixer", "channel_rack", "playlist", "piano_roll", "browser"}

func windowDefinitions() []Tool {
	return []Tool{
		{
			Name:        "window_read",
			Description: "Read visibility and focus for FL Studio windows (mixer, channel_rack, playlist, piano_roll, browser).",
			Effect:      Reads,
			ReturnType:  `Array<{ name: string; visible: boolean; focused: boolean }>`,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action": map[string]any{"type": "string", "enum": []string{"state"}},
				},
			},
		},
		{
			Name:        "window",
			Description: "Show, hide, or focus an FL Studio window (mixer, channel_rack, playlist, piano_roll, browser) or display a hint message. Window and UI actions are not undoable.",
			Effect:      Changes,
			ReturnType:  `{ action: string; window?: string; confirmed: boolean; undoable: boolean; windows?: Array<WindowInfo>; note: string }`,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action":  map[string]any{"type": "string", "enum": []string{"show", "hide", "focus", "hint"}},
					"window":  map[string]any{"type": "string", "enum": windowNamesEnum},
					"message": map[string]any{"type": "string"},
				},
				"required": []string{"action"},
			},
		},
	}
}

func (t *Tools) callWindowRead(args json.RawMessage) Result {
	source, ok := t.daw.(daw.WindowClient)
	if !ok {
		return failure("not_supported", "Window state access is unavailable.")
	}
	var v struct {
		Action string `json:"action"`
	}
	if len(args) > 0 && json.Unmarshal(args, &v) != nil {
		return invalidArguments("Invalid window_read arguments.")
	}
	if v.Action != "" && v.Action != "state" {
		return invalidArguments("Unknown window_read action.")
	}
	list, err := source.Windows(readTimeout)
	if err != nil {
		return failure("daw_command_failed", err.Error())
	}
	return Result{Value: list}
}

func (t *Tools) callWindowWrite(args json.RawMessage) Result {
	source, ok := t.daw.(daw.WindowClient)
	if !ok {
		return failure("not_supported", "Window control is unavailable.")
	}
	var v windowWriteArgs
	if json.Unmarshal(args, &v) != nil {
		return invalidArguments("Invalid window arguments.")
	}
	if v.Action != "hint" && !isValidWindow(v.Window) {
		return invalidArguments("Valid window (mixer, channel_rack, playlist, piano_roll, browser) is required.")
	}
	if t.dryRun {
		return Result{Value: Planned{Description: fmt.Sprintf("%s window UI (not undoable)", v.Action)}}
	}
	var err error
	switch v.Action {
	case "show":
		err = source.ShowWindow(v.Window)
	case "hide":
		err = source.HideWindow(v.Window)
	case "focus":
		err = source.FocusWindow(v.Window)
	case "hint":
		err = source.SetHintMsg(v.Message)
	default:
		return invalidArguments("Unknown window action.")
	}
	if err != nil {
		return failure("daw_command_failed", err.Error())
	}
	out := map[string]any{
		"action":    v.Action,
		"confirmed": true,
		"undoable":  false,
		"note":      "Window and hint actions cannot be reversed by Tonelab undo.",
	}
	if v.Action != "hint" {
		out["window"] = v.Window
		if list, listErr := source.Windows(confirmTimeout); listErr == nil {
			out["windows"] = list
		}
	}
	return Result{Value: out}
}

func isValidWindow(name string) bool {
	for _, w := range windowNamesEnum {
		if w == name {
			return true
		}
	}
	return false
}
