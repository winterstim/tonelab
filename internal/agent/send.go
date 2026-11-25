package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"go.opentelemetry.io/otel"

	"github.com/winterstim/tonelab/internal/daw"
)

type sendReader interface {
	ReadTrackSendVolume(track, destination int, timeout time.Duration) (float64, error)
}

func sendDefinitions() []Tool {
	var definitions []Tool
	for _, name := range []string{"get_send_level", "set_send_level"} {
		props := map[string]any{
			"track_id":    map[string]any{"type": "integer", "minimum": 1},
			"destination": map[string]any{"type": "integer", "minimum": 1},
		}
		required := []string{"track_id", "destination"}
		tool := Tool{Name: name, Description: "Read the normalized send level between two mixer tracks."}
		if name == "set_send_level" {
			props["value"] = map[string]any{"type": "number", "minimum": 0, "maximum": 1}
			required = append(required, "value")
			tool.Effect = Changes
			tool.Description = "Set the normalized send level between two mixer tracks."
		}
		tool.InputSchema = map[string]any{"type": "object", "properties": props, "required": required}
		definitions = append(definitions, tool)
	}
	return definitions
}

func (t *Tools) sendLevel(ctx context.Context, name string, args json.RawMessage) Result {
	var req struct {
		Track       int      `json:"track_id"`
		Destination int      `json:"destination"`
		Value       *float64 `json:"value"`
	}
	writing := name == "set_send_level"
	if json.Unmarshal(args, &req) != nil || req.Track < 1 || req.Destination < 1 || (writing && (req.Value == nil || *req.Value < 0 || *req.Value > 1)) {
		return invalidArguments("Use positive track and destination IDs and, for writes, a value between 0 and 1.")
	}
	param := fmt.Sprintf("send:%d", req.Destination)
	source, ok := t.daw.(sendReader)
	if !writing {
		if !ok {
			return domainFailure(daw.ErrNotReadable)
		}
		value, err := source.ReadTrackSendVolume(req.Track, req.Destination, confirmTimeout)
		if err != nil {
			return domainFailure(err)
		}
		return Result{Value: value}
	}
	if t.dryRun {
		return Result{Value: Planned{Description: fmt.Sprintf("Set send from track %d to track %d to %.3g", req.Track, req.Destination, *req.Value)}}
	}
	if err := t.daw.SetTrackSendVolume(req.Track, req.Destination, *req.Value); err != nil {
		return domainFailure(err)
	}
	applied := Applied{Track: req.Track, Param: param, Requested: *req.Value}
	_, span := otel.Tracer("tonelab/agent").Start(ctx, "readback.confirm")
	defer span.End()
	if ok {
		if value, err := source.ReadTrackSendVolume(req.Track, req.Destination, confirmTimeout); err == nil {
			applied.Confirmed = value
			return Result{Value: applied}
		}
	}
	applied.Note = "The DAW did not report this send level back, so the change is unverified."
	return Result{Value: applied}
}
