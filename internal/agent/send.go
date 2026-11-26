package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"time"

	"github.com/winterstim/tonelab/internal/daw"
)

type sendReader interface {
	ReadSendState(track, destination int, timeout time.Duration) (daw.SendState, error)
	RemoveSend(track, destination int) error
}

func sendDefinitions() []Tool {
	var definitions []Tool
	for _, name := range []string{"get_send_level", "set_send_level", "remove_send"} {
		props := map[string]any{
			"track_id":    map[string]any{"type": "integer", "minimum": 1},
			"destination": map[string]any{"type": "integer", "minimum": 1},
		}
		required := []string{"track_id", "destination"}
		tool := Tool{
			Name:        name,
			Description: "Read the normalized send level between two mixer tracks.",
			ReturnType:  "{ routed: boolean; value: number; db_estimate?: number }",
		}
		if name == "set_send_level" {
			props["value"] = map[string]any{"type": "number", "minimum": 0, "maximum": 1}
			props["db"] = map[string]any{"type": "number", "minimum": -100, "maximum": 5.6}
			tool.Effect = Changes
			tool.Description = "Set a send using normalized value or db (fader curve estimate)."
			tool.ReturnType = "{ track: number; param: string; requested: { routed: boolean; value: number }; confirmed?: { routed: boolean; value: number }; note?: string }"
		}
		if name == "remove_send" {
			tool.Effect = Changes
			tool.Description = "Remove the route between two mixer tracks."
			tool.ReturnType = "{ track: number; param: string; requested: { routed: boolean; value: number }; confirmed?: { routed: boolean; value: number }; note?: string }"
		}
		tool.InputSchema = map[string]any{"type": "object", "properties": props, "required": required}
		if name == "set_send_level" {
			tool.InputSchema["oneOf"] = []map[string]any{{"required": []string{"value"}}, {"required": []string{"db"}}}
		}
		definitions = append(definitions, tool)
	}
	return definitions
}

type sendArgs struct {
	Track       int      `json:"track_id"`
	Destination int      `json:"destination"`
	Value       *float64 `json:"value"`
	DB          *float64 `json:"db"`
}

func (t *Tools) sendLevel(ctx context.Context, name string, args json.RawMessage) Result {
	var req sendArgs
	writing := name == "set_send_level"
	changing := writing || name == "remove_send"
	if json.Unmarshal(args, &req) != nil || req.Track < 1 || req.Destination < 1 {
		return invalidArguments("Use positive track and destination IDs and a value between 0 and 1 for a level write.")
	}
	if writing {
		if rejected := validateSendValue(&req); rejected != nil {
			return *rejected
		}
	}

	source, ok := t.daw.(sendReader)
	if !ok {
		return domainFailure(daw.ErrNotReadable)
	}
	if changing {
		if errRes := t.guardUnnamedTrack(ctx, req.Track); errRes != nil {
			return *errRes
		}
	}
	if t.dryRun && changing {
		return Result{Value: Planned{Description: fmt.Sprintf("%s from track %d to track %d", name, req.Track, req.Destination)}}
	}
	read := func() (daw.SendState, error) { return source.ReadSendState(req.Track, req.Destination, confirmTimeout) }
	old, err := read()
	if err != nil {
		return domainFailure(err)
	}
	if !changing {
		return Result{Value: old}
	}
	desired := daw.SendState{}
	if writing {
		desired = daw.SendState{Routed: true, Value: *req.Value}
	}
	return t.writeSend(ctx, req, source, read, old, desired)
}

func (t *Tools) writeSend(ctx context.Context, req sendArgs, source sendReader, read func() (daw.SendState, error), old, desired daw.SendState) Result {
	write := func(state daw.SendState) error {
		if state.Routed {
			return t.daw.SetTrackSendVolume(req.Track, req.Destination, state.Value)
		}
		return source.RemoveSend(req.Track, req.Destination)
	}
	if err := write(desired); err != nil {
		return domainFailure(err)
	}
	if old != desired {
		t.recordWrite(ctx, undoEntry{Track: req.Track, Param: fmt.Sprintf("send:%d", req.Destination), Value: old, restore: func(context.Context) bool {
			if err := write(old); err != nil {
				return false
			}
			got, err := read()
			return err == nil && got.Routed == old.Routed && math.Abs(got.Value-old.Value) <= 1e-6
		}})
	}
	_, span := startReadbackSpan(ctx)
	defer span.End()
	actual, err := read()
	applied := Applied{Track: req.Track, Param: fmt.Sprintf("send:%d", req.Destination), Requested: desired}
	if err != nil {
		applied.Note = err.Error()
	} else {
		applied.Confirmed = actual
	}
	return Result{Value: applied}
}

func validateSendValue(req *sendArgs) *Result {
	if (req.DB == nil) == (req.Value == nil) {
		return rejectedMixerValue("Specify exactly one of value or db.")
	}
	if req.DB != nil {
		value, err := daw.VolumeFromDB(*req.DB)
		if err != nil {
			return rejectedMixerValue("Send dB must be between -100 and +5.6.")
		}
		req.Value = &value
	}
	if *req.Value < 0 || *req.Value > 1 {
		return rejectedMixerValue("Send value must be between 0 and 1.")
	}
	return nil
}
