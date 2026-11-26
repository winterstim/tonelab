package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"time"

	"github.com/winterstim/tonelab/internal/daw"
)

type markerReadArgs struct {
	Cursor int `json:"cursor"`
	Limit  int `json:"limit"`
}

type markerWriteArgs struct {
	Action string `json:"action"`
	Name   string `json:"name"`
	Ticks  *int   `json:"ticks"`
	Delta  int    `json:"delta"`
	Select bool   `json:"select"`
}

type transportWriteArgs struct {
	Action  string   `json:"action"`
	Value   *float64 `json:"value"`
	Mode    string   `json:"mode"`
	Speed   *float64 `json:"speed"`
	Enabled *bool    `json:"enabled"`
	BPM     *float64 `json:"bpm"`
}

func markerTransportDefinitions(hasMarker, hasTransport bool) []Tool {
	var out []Tool
	if hasMarker {
		out = append(out,
			Tool{
				Name:        "marker_read",
				Description: "List arrangement time markers (0-based index and name).",
				Effect:      Reads,
				ReturnType:  `Array<{ index: number; name: string }>`,
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"action": map[string]any{"type": "string", "enum": []string{"list"}},
						"cursor": map[string]any{"type": "integer", "minimum": 0},
						"limit":  map[string]any{"type": "integer", "minimum": 1, "maximum": 200},
					},
				},
			},
			Tool{
				Name:        "marker",
				Description: "Add an arrangement marker (not undoable) or jump relative to markers (delta e.g. -1 or +1).",
				Effect:      Changes,
				ReturnType:  `{ action: string; confirmed?: boolean; undoable: boolean; note?: string; markers?: Array<{ index: number; name: string }> }`,
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"action": map[string]any{"type": "string", "enum": []string{"add", "jump"}},
						"name":   map[string]any{"type": "string"},
						"ticks":  map[string]any{"type": "integer", "minimum": 0},
						"delta":  map[string]any{"type": "integer"},
						"select": map[string]any{"type": "boolean"},
					},
					"required": []string{"action"},
				},
			},
		)
	}
	if hasTransport {
		out = append(out, Tool{
			Name:        "transport",
			Description: "Adjust transport position (0.0 to 1.0), loop_mode (pattern or song), playback_speed (0.25 to 4.0, cannot be read back or undone), recording, tempo (10 to 522 BPM), metronome, or precount.",
			Effect:      Changes,
			ReturnType:  `{ action: string; confirmed: boolean; undoable: boolean; read_back?: unknown; note?: string }`,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action": map[string]any{
						"type": "string",
						"enum": []string{"position", "loop_mode", "playback_speed", "recording", "tempo", "metronome", "precount"},
					},
					"value":   map[string]any{"type": "number", "minimum": 0, "maximum": 1},
					"mode":    map[string]any{"type": "string", "enum": []string{daw.LoopPattern, daw.LoopSong}},
					"speed":   map[string]any{"type": "number", "minimum": 0.25, "maximum": 4.0},
					"enabled": map[string]any{"type": "boolean"},
					"bpm":     map[string]any{"type": "number", "minimum": 10, "maximum": 522},
				},
				"required": []string{"action"},
			},
		})
	}
	return out
}

func (t *Tools) callMarkerRead(args json.RawMessage) Result {
	source, ok := t.daw.(daw.MarkerClient)
	if !ok {
		return failure("not_supported", "Arrangement marker access is unavailable.")
	}
	var v markerReadArgs
	if len(args) > 0 && json.Unmarshal(args, &v) != nil {
		return invalidArguments("Invalid marker read arguments.")
	}
	markers, err := source.Markers(listTimeout)
	if err != nil {
		return failure("daw_command_failed", err.Error())
	}
	res := paginate(args, markers)
	res.UntrustedData = untrustedProjectDataNote
	return res
}

func (t *Tools) callMarkerWrite(ctx context.Context, args json.RawMessage) Result {
	source, ok := t.daw.(daw.MarkerClient)
	if !ok {
		return failure("not_supported", "Arrangement marker access is unavailable.")
	}
	var v markerWriteArgs
	if json.Unmarshal(args, &v) != nil {
		return invalidArguments("Invalid marker arguments.")
	}
	switch v.Action {
	case "add":
		if v.Ticks != nil && *v.Ticks < 0 {
			return invalidArguments("ticks must be >= 0.")
		}
		if t.dryRun {
			return Result{Value: Planned{Description: fmt.Sprintf("add marker %q (not undoable)", v.Name)}}
		}
		if err := source.AddMarker(v.Name, v.Ticks); err != nil {
			return failure("daw_command_failed", err.Error())
		}
		out := map[string]any{
			"action":    "add",
			"confirmed": true,
			"undoable":  false,
			"note":      "FL Studio cannot remove time markers via scripting; marker add is not undoable.",
		}
		if markers, err := source.Markers(readTimeout); err == nil {
			out["markers"] = markers
		}
		return Result{Value: out, UntrustedData: untrustedProjectDataNote}
	case "jump":
		return t.callMarkerJump(ctx, source, v)
	default:
		return invalidArguments("Unknown marker action.")
	}
}

func (t *Tools) callMarkerJump(ctx context.Context, source daw.MarkerClient, v markerWriteArgs) Result {
	if v.Delta == 0 {
		return invalidArguments("delta must be non-zero.")
	}
	if t.dryRun {
		return Result{Value: Planned{Description: fmt.Sprintf("jump marker by %d", v.Delta)}}
	}
	posClient, hasPos := t.daw.(daw.TransportPositionClient)
	stClient, hasState := t.daw.(interface {
		TransportState(time.Duration) (daw.TransportState, error)
	})
	var oldPos float64
	canUndo := false
	if hasPos && hasState {
		if st, err := stClient.TransportState(readTimeout); err == nil {
			oldPos = st.Position
			canUndo = true
		}
	}
	if err := source.JumpToMarker(v.Delta, v.Select); err != nil {
		return failure("daw_command_failed", err.Error())
	}
	if canUndo {
		t.recordWrite(ctx, undoEntry{
			Track: 0,
			Param: "marker:jump",
			Value: oldPos,
			restore: func(context.Context) bool {
				return posClient.SetSongPosition(oldPos) == nil
			},
		})
	}
	return Result{Value: map[string]any{"action": "jump", "confirmed": true, "undoable": canUndo}}
}

func (t *Tools) callTransportControl(ctx context.Context, args json.RawMessage) Result {
	source, ok := t.daw.(daw.TransportPositionClient)
	if !ok {
		return failure("not_supported", "Extended transport control is unavailable.")
	}
	var v transportWriteArgs
	if json.Unmarshal(args, &v) != nil {
		return invalidArguments("Invalid transport arguments.")
	}
	switch v.Action {
	case "position":
		return t.callTransportPosition(ctx, source, v.Value)
	case "loop_mode":
		return t.callTransportLoopMode(ctx, source, v.Mode)
	case "playback_speed":
		return t.callTransportSpeed(source, v.Speed)
	case "recording", "tempo", "metronome", "precount":
		return t.callTransportExtra(ctx, v)
	default:
		return invalidArguments("Unknown transport action.")
	}
}

type transportStateReader interface {
	TransportState(time.Duration) (daw.TransportState, error)
}

func (t *Tools) callTransportExtra(ctx context.Context, v transportWriteArgs) Result {
	extra, ok := t.daw.(daw.TransportExtraClient)
	if !ok {
		return failure("not_supported", "Extended transport control is unavailable.")
	}
	spec, errRes := prepareTransportExtra(v, extra)
	if errRes != nil {
		return *errRes
	}
	if t.dryRun {
		return Result{Value: Planned{Description: fmt.Sprintf("update transport %s", v.Action)}}
	}
	reader, hasReader := t.daw.(transportStateReader)
	var prior daw.TransportState
	if hasReader {
		var err error
		prior, err = reader.TransportState(readTimeout)
		if err != nil {
			return failure("value_unknown", err.Error())
		}
	}
	if err := spec.apply(); err != nil {
		return failure("daw_command_failed", err.Error())
	}
	confirmed := false
	var after daw.TransportState
	if hasReader {
		if st, err := reader.TransportState(confirmTimeout); err == nil {
			after = st
			confirmed = spec.matches(st)
		}
	}
	if hasReader {
		t.recordWrite(ctx, undoEntry{
			Track: 0,
			Param: "transport:" + v.Action,
			Value: spec.oldValue(prior),
			restore: func(context.Context) bool {
				return spec.restore(prior)
			},
		})
	}
	return Result{Value: map[string]any{"action": v.Action, "confirmed": confirmed, "undoable": hasReader, "read_back": after}}
}

type transportExtraSpec struct {
	apply    func() error
	matches  func(daw.TransportState) bool
	oldValue func(daw.TransportState) any
	restore  func(daw.TransportState) bool
}

func prepareTransportExtra(v transportWriteArgs, extra daw.TransportExtraClient) (transportExtraSpec, *Result) {
	if v.Action == "tempo" {
		if v.BPM == nil || math.IsNaN(*v.BPM) || *v.BPM < 10 || *v.BPM > 522 {
			res := invalidArguments("bpm must be between 10 and 522.")
			return transportExtraSpec{}, &res
		}
		bpm := *v.BPM
		return transportExtraSpec{
			apply:    func() error { return extra.SetTempo(bpm) },
			matches:  func(s daw.TransportState) bool { return math.Abs(s.TempoBPM-bpm) <= 0.1 },
			oldValue: func(s daw.TransportState) any { return s.TempoBPM },
			restore:  func(s daw.TransportState) bool { return extra.SetTempo(s.TempoBPM) == nil },
		}, nil
	}
	if v.Enabled == nil {
		res := invalidArguments("enabled boolean is required.")
		return transportExtraSpec{}, &res
	}
	on := *v.Enabled
	switch v.Action {
	case "recording":
		return transportExtraSpec{
			apply:    func() error { return extra.SetRecording(on) },
			matches:  func(s daw.TransportState) bool { return s.Recording == on },
			oldValue: func(s daw.TransportState) any { return s.Recording },
			restore:  func(s daw.TransportState) bool { return extra.SetRecording(s.Recording) == nil },
		}, nil
	case "metronome":
		return transportExtraSpec{
			apply:    func() error { return extra.SetMetronome(on) },
			matches:  func(s daw.TransportState) bool { return s.Metronome == on },
			oldValue: func(s daw.TransportState) any { return s.Metronome },
			restore:  func(s daw.TransportState) bool { return extra.SetMetronome(s.Metronome) == nil },
		}, nil
	default:
		return transportExtraSpec{
			apply:    func() error { return extra.SetPrecount(on) },
			matches:  func(s daw.TransportState) bool { return s.Precount == on },
			oldValue: func(s daw.TransportState) any { return s.Precount },
			restore:  func(s daw.TransportState) bool { return extra.SetPrecount(s.Precount) == nil },
		}, nil
	}
}

func (t *Tools) callTransportPosition(ctx context.Context, source daw.TransportPositionClient, val *float64) Result {
	if val == nil || *val < 0 || *val > 1 {
		return invalidArguments("position value must be between 0 and 1.")
	}
	if t.dryRun {
		return Result{Value: Planned{Description: fmt.Sprintf("move playback position to %v", *val)}}
	}
	stClient, hasState := t.daw.(interface {
		TransportState(time.Duration) (daw.TransportState, error)
	})
	var oldPos float64
	if hasState {
		st, err := stClient.TransportState(readTimeout)
		if err != nil {
			return failure("value_unknown", err.Error())
		}
		oldPos = st.Position
	}
	if err := source.SetSongPosition(*val); err != nil {
		return failure("daw_command_failed", err.Error())
	}
	confirmed := false
	var after daw.TransportState
	if hasState {
		st, err := stClient.TransportState(confirmTimeout)
		if err == nil {
			after = st
			confirmed = math.Abs(st.Position-*val) <= 0.01
		}
	}
	t.recordWrite(ctx, undoEntry{
		Track: 0,
		Param: "transport:position",
		Value: oldPos,
		restore: func(context.Context) bool {
			return source.SetSongPosition(oldPos) == nil
		},
	})
	return Result{Value: map[string]any{"action": "position", "confirmed": confirmed, "undoable": true, "read_back": after}}
}

func (t *Tools) callTransportLoopMode(ctx context.Context, source daw.TransportPositionClient, mode string) Result {
	if mode != daw.LoopPattern && mode != daw.LoopSong {
		return invalidArguments("mode must be pattern or song.")
	}
	if t.dryRun {
		return Result{Value: Planned{Description: "switch loop mode to " + mode}}
	}
	stClient, hasState := t.daw.(interface {
		TransportState(time.Duration) (daw.TransportState, error)
	})
	oldMode := ""
	if hasState {
		st, err := stClient.TransportState(readTimeout)
		if err != nil {
			return failure("value_unknown", err.Error())
		}
		oldMode = st.LoopMode
	}
	if err := source.SetLoopMode(mode); err != nil {
		return failure("daw_command_failed", err.Error())
	}
	confirmed := false
	var after daw.TransportState
	if hasState {
		st, err := stClient.TransportState(confirmTimeout)
		if err == nil {
			after = st
			confirmed = st.LoopMode == mode
		}
	}
	if oldMode != "" {
		t.recordWrite(ctx, undoEntry{
			Track: 0,
			Param: "transport:loop_mode",
			Value: oldMode,
			restore: func(context.Context) bool {
				return source.SetLoopMode(oldMode) == nil
			},
		})
	}
	return Result{Value: map[string]any{"action": "loop_mode", "confirmed": confirmed, "undoable": oldMode != "", "read_back": after}}
}

func (t *Tools) callTransportSpeed(source daw.TransportPositionClient, speed *float64) Result {
	if speed == nil || *speed < 0.25 || *speed > 4.0 {
		return invalidArguments("playback speed must be between 0.25 and 4.0.")
	}
	if t.dryRun {
		return Result{Value: Planned{Description: fmt.Sprintf("set playback speed to %v (not undoable)", *speed)}}
	}
	if err := source.SetPlaybackSpeed(*speed); err != nil {
		return failure("daw_command_failed", err.Error())
	}
	return Result{Value: map[string]any{
		"action":    "playback_speed",
		"confirmed": false,
		"undoable":  false,
		"note":      "FL Studio has no playback speed getter; change cannot be read back or undone.",
	}}
}
