package agent

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/winterstim/tonelab/internal/daw"
)

type channelReadArgs struct {
	Action  string `json:"action"`
	Channel int    `json:"channel_id"`
	Pattern int    `json:"pattern_id"`
	Steps   int    `json:"steps"`
}

type channelStepArg struct {
	Step int  `json:"step"`
	On   bool `json:"on"`
}

type channelWriteArgs struct {
	Action    string           `json:"action"`
	Channel   int              `json:"channel_id"`
	Name      *string          `json:"name"`
	Color     *string          `json:"color"`
	Track     *int             `json:"track_id"`
	Value     *float64         `json:"value"`
	DB        *float64         `json:"db"`
	Percent   *float64         `json:"percent"`
	Cents     *float64         `json:"cents"`
	Enabled   *bool            `json:"enabled"`
	Exclusive bool             `json:"exclusive"`
	Pattern   int              `json:"pattern_id"`
	Steps     []channelStepArg `json:"steps"`
	StartOnly *bool            `json:"start_only"`
	Visible   *bool            `json:"visible"`
}

func channelDefinitions() []Tool {
	chProp := map[string]any{"type": "integer", "minimum": 1}
	return []Tool{
		channelReadDefinition(chProp),
		channelWriteDefinition(chProp),
	}
}

func channelReadDefinition(chProp map[string]any) Tool {
	return Tool{
		Name:        "channel_read",
		Description: "Read channel rack channels and step sequencer bits (1-based channel_id and step). Action list returns all channels; details returns one channel; steps reads step sequencer bits in the active pattern.",
		Effect:      Reads,
		ReturnType:  `Array<Channel> | Channel | { channel_id: number; pattern_id: number; steps: Array<{ step: number; on: boolean }> }`,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action":     map[string]any{"type": "string", "enum": []string{"list", "details", "steps"}},
				"channel_id": chProp,
				"pattern_id": map[string]any{"type": "integer", "minimum": 1},
				"steps":      map[string]any{"type": "integer", "minimum": 1, "maximum": 64},
				"cursor":     map[string]any{"type": "integer", "minimum": 0},
				"limit":      map[string]any{"type": "integer", "minimum": 1, "maximum": 200},
			},
			"required": []string{"action"},
		},
	}
}

func channelWriteDefinition(chProp map[string]any) Tool {
	return Tool{
		Name:        "channel",
		Description: "Modify a 1-based channel rack channel (name, #RRGGBB color, target_track, volume/db, pan/percent, pitch/cents, mute, solo, select, batched steps, quick_quantize, editor). Batch all grid edits into steps. quick_quantize and editor are not undoable.",
		Effect:      Changes,
		ReturnType:  `{ channel_id: number; action: string; confirmed?: boolean; undoable?: boolean; read_back?: unknown; note?: string }`,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action": map[string]any{
					"type": "string",
					"enum": []string{
						"name", "color", "target_track", "volume",
						"pan", "pitch", "mute", "solo", "select",
						"steps", "quick_quantize", "editor",
					},
				},
				"channel_id": chProp,
				"name":       map[string]any{"type": "string"},
				"color":      map[string]any{"type": "string", "description": "Hex color as #RRGGBB"},
				"track_id":   map[string]any{"type": "integer", "minimum": 0, "description": "Mixer track (0 = Master)"},
				"value":      map[string]any{"type": "number"},
				"db":         map[string]any{"type": "number", "minimum": -100, "maximum": 5.6},
				"percent":    map[string]any{"type": "number", "minimum": -100, "maximum": 100},
				"cents":      map[string]any{"type": "number", "minimum": -4800, "maximum": 4800},
				"enabled":    map[string]any{"type": "boolean"},
				"exclusive":  map[string]any{"type": "boolean"},
				"pattern_id": map[string]any{"type": "integer", "minimum": 1},
				"steps": map[string]any{
					"type":     "array",
					"minItems": 1,
					"maxItems": 128,
					"items": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"step": map[string]any{"type": "integer", "minimum": 1},
							"on":   map[string]any{"type": "boolean"},
						},
						"required": []string{"step", "on"},
					},
				},
				"start_only": map[string]any{"type": "boolean"},
				"visible":    map[string]any{"type": "boolean"},
			},
			"required": []string{"action", "channel_id"},
		},
	}
}

func (t *Tools) callChannelRead(args json.RawMessage) Result {
	source, ok := t.daw.(daw.ChannelClient)
	if !ok {
		return failure("not_supported", "Channel rack access is unavailable.")
	}
	var v channelReadArgs
	if json.Unmarshal(args, &v) != nil {
		return invalidArguments("Invalid channel read arguments.")
	}
	switch v.Action {
	case "list":
		list, err := source.Channels(listTimeout)
		if err != nil {
			return failure("daw_command_failed", err.Error())
		}
		res := paginate(args, list)
		res.UntrustedData = untrustedProjectDataNote
		return res
	case "details":
		if v.Channel < 1 {
			return invalidArguments("Channel id must start at 1.")
		}
		ch, err := source.Channel(v.Channel, readTimeout)
		if err != nil {
			return failure("daw_command_failed", err.Error())
		}
		return Result{Value: ch, UntrustedData: untrustedProjectDataNote}
	case "steps":
		return callChannelStepsRead(source, v)
	default:
		return invalidArguments("Unknown channel_read action.")
	}
}

func callChannelStepsRead(source daw.ChannelClient, v channelReadArgs) Result {
	if v.Channel < 1 {
		return invalidArguments("Channel id must start at 1.")
	}
	count := v.Steps
	if count == 0 {
		count = 16
	}
	grid, err := source.ChannelSteps(v.Channel, v.Pattern, count, readTimeout)
	if err != nil {
		return failure("daw_command_failed", err.Error())
	}
	return Result{Value: grid}
}

func (t *Tools) callChannelWrite(ctx context.Context, args json.RawMessage) Result {
	source, ok := t.daw.(daw.ChannelClient)
	if !ok {
		return failure("not_supported", "Channel rack access is unavailable.")
	}
	var v channelWriteArgs
	if json.Unmarshal(args, &v) != nil || v.Channel < 1 {
		return invalidArguments("Invalid channel write arguments.")
	}
	if errRes := t.guardChannelMutation(ctx, v); errRes != nil {
		return *errRes
	}
	switch v.Action {
	case "quick_quantize", "editor":
		return t.callChannelNonUndoable(source, v)
	case "steps":
		return t.callChannelStepsWrite(ctx, source, v)
	case "name", "color", "target_track", "volume", "pan", "pitch", "mute", "solo", "select":
		return t.callChannelPropWrite(ctx, source, v)
	default:
		return invalidArguments("Unknown channel action.")
	}
}

func (t *Tools) guardChannelMutation(ctx context.Context, v channelWriteArgs) *Result {
	switch v.Action {
	case "select", "editor":
		return nil
	default:
		return t.guardUnnamedChannel(ctx, v.Channel)
	}
}

func (t *Tools) callChannelNonUndoable(source daw.ChannelClient, v channelWriteArgs) Result {
	if t.dryRun {
		return Result{Value: Planned{Description: fmt.Sprintf("%s on channel %d (not undoable)", v.Action, v.Channel)}}
	}
	var err error
	if v.Action == "quick_quantize" {
		startOnly := true
		if v.StartOnly != nil {
			startOnly = *v.StartOnly
		}
		err = source.QuickQuantizeChannel(v.Channel, startOnly)
	} else {
		err = source.ShowChannelEditor(v.Channel, v.Visible)
	}
	if err != nil {
		return failure("daw_command_failed", err.Error())
	}
	return Result{Value: map[string]any{
		"channel_id": v.Channel,
		"action":     v.Action,
		"confirmed":  true,
		"undoable":   false,
		"note":       v.Action + " cannot be reversed by Tonelab undo.",
	}}
}

func (t *Tools) callChannelStepsWrite(ctx context.Context, source daw.ChannelClient, v channelWriteArgs) Result {
	steps, maxStep, errRes := parseChannelStepArgs(v.Steps)
	if errRes != nil {
		return *errRes
	}
	if t.dryRun {
		return Result{Value: Planned{Description: fmt.Sprintf("update %d steps on channel %d", len(steps), v.Channel)}}
	}
	priorGrid, err := readPriorChannelSteps(source, v, maxStep)
	if err != nil {
		return failure("value_unknown", err.Error())
	}
	if err := source.SetChannelSteps(v.Channel, v.Pattern, steps); err != nil {
		return failure("daw_command_failed", err.Error())
	}
	confirmed, readBack := confirmChannelSteps(source, v.Channel, priorGrid.Pattern, maxStep, steps)
	t.recordWrite(ctx, undoEntry{
		Track: v.Channel,
		Param: fmt.Sprintf("channel:%d:steps_set", v.Channel),
		Value: len(steps),
		restore: func(context.Context) bool {
			restoreBits := restoreStepBits(priorGrid.Steps, steps)
			if err := source.SetChannelSteps(v.Channel, priorGrid.Pattern, restoreBits); err != nil {
				return false
			}
			ok, _ := confirmChannelSteps(source, v.Channel, priorGrid.Pattern, maxStep, restoreBits)
			return ok
		},
	})
	return Result{Value: map[string]any{
		"channel_id": v.Channel,
		"action":     v.Action,
		"confirmed":  confirmed,
		"undoable":   true,
		"read_back":  readBack,
	}}
}

func parseChannelStepArgs(raw []channelStepArg) ([]daw.StepBit, int, *Result) {
	if len(raw) == 0 || len(raw) > 128 {
		res := invalidArguments("Provide between 1 and 128 steps.")
		return nil, 0, &res
	}
	steps := make([]daw.StepBit, 0, len(raw))
	maxStep := 0
	for _, s := range raw {
		if s.Step < 1 {
			res := invalidArguments("Step number must start at 1.")
			return nil, 0, &res
		}
		if s.Step > maxStep {
			maxStep = s.Step
		}
		steps = append(steps, daw.StepBit{Step: s.Step, On: s.On})
	}
	return steps, maxStep, nil
}

func readPriorChannelSteps(source daw.ChannelClient, v channelWriteArgs, maxStep int) (daw.StepGrid, error) {
	readCount := min(64, max(16, maxStep))
	if v.Pattern == 0 {
		return source.ChannelSteps(v.Channel, 0, readCount, readTimeout)
	}
	if grid, err := source.ChannelSteps(v.Channel, v.Pattern, readCount, readTimeout); err == nil {
		return grid, nil
	}
	if jumper, ok := any(source).(interface{ JumpToPattern(int) error }); ok {
		if jErr := jumper.JumpToPattern(v.Pattern); jErr != nil {
			return daw.StepGrid{}, jErr
		}
	}
	return source.ChannelSteps(v.Channel, v.Pattern, readCount, readTimeout)
}

func confirmChannelSteps(source daw.ChannelClient, ch, pat, maxStep int, want []daw.StepBit) (bool, daw.StepGrid) {
	readCount := min(64, max(16, maxStep))
	grid, err := source.ChannelSteps(ch, pat, readCount, confirmTimeout)
	if err != nil {
		return false, daw.StepGrid{}
	}
	state := make(map[int]bool, len(grid.Steps))
	for _, s := range grid.Steps {
		state[s.Step] = s.On
	}
	for _, w := range want {
		if w.Step <= readCount && state[w.Step] != w.On {
			return false, grid
		}
	}
	return true, grid
}

func restoreStepBits(prior []daw.StepBit, edited []daw.StepBit) []daw.StepBit {
	oldMap := make(map[int]bool, len(prior))
	for _, s := range prior {
		oldMap[s.Step] = s.On
	}
	seen := map[int]bool{}
	out := make([]daw.StepBit, 0, len(edited))
	for _, e := range edited {
		if seen[e.Step] {
			continue
		}
		seen[e.Step] = true
		out = append(out, daw.StepBit{Step: e.Step, On: oldMap[e.Step]})
	}
	return out
}

func (t *Tools) callChannelPropWrite(ctx context.Context, source daw.ChannelClient, v channelWriteArgs) Result {
	spec, errRes := prepareChannelProp(v)
	if errRes != nil {
		return *errRes
	}
	if t.dryRun {
		return Result{Value: Planned{Description: fmt.Sprintf("%s on channel %d", v.Action, v.Channel)}}
	}
	prior, err := source.Channel(v.Channel, readTimeout)
	if err != nil {
		return failure("value_unknown", err.Error())
	}
	var allChannels []daw.Channel
	if v.Action == "select" && v.Exclusive {
		var chErr error
		allChannels, chErr = source.Channels(readTimeout)
		if chErr != nil {
			return failure("value_unknown", chErr.Error())
		}
	}
	if err := spec.apply(source); err != nil {
		return failure("daw_command_failed", err.Error())
	}
	after, err := source.Channel(v.Channel, confirmTimeout)
	confirmed := err == nil && spec.matches(after)
	t.recordWrite(ctx, undoEntry{
		Track: v.Channel,
		Param: fmt.Sprintf("channel:%d:%s", v.Channel, v.Action),
		Value: spec.oldValue(prior),
		restore: func(context.Context) bool {
			return spec.restore(source, prior, allChannels)
		},
	})
	return Result{Value: map[string]any{
		"channel_id": v.Channel,
		"action":     v.Action,
		"confirmed":  confirmed,
		"undoable":   true,
		"read_back":  after,
	}, UntrustedData: untrustedProjectDataNote}
}
