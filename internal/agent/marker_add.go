package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/winterstim/tonelab/internal/daw"
)

// callMarkerAdd places a named marker at a tick (from bar, ticks, or the
// current position). FL keeps one marker per tick and removes a marker by
// adding again at its tick, which is what undo does.
func (t *Tools) callMarkerAdd(ctx context.Context, source daw.MarkerClient, v markerWriteArgs) Result {
	name := strings.TrimSpace(v.Name)
	if name == "" {
		return invalidArguments("name is required.")
	}
	if v.Ticks != nil && *v.Ticks < 0 {
		return invalidArguments("ticks must be >= 0.")
	}
	if v.Bar != nil && *v.Bar < 1 {
		return invalidArguments("bar must be 1 or greater.")
	}
	if t.dryRun {
		return Result{Value: Planned{Description: fmt.Sprintf("add marker %q", name)}}
	}
	reader, ok := t.daw.(transportStateReader)
	if !ok {
		return failure("not_supported", "Transport state is unavailable.")
	}
	st, err := reader.TransportState(readTimeout)
	if err != nil {
		return failure("value_unknown", err.Error())
	}
	at := st.PositionTicks
	switch {
	case v.Ticks != nil:
		at = *v.Ticks
	case v.Bar != nil:
		at = daw.TicksFromBar(*v.Bar, st.PPQ)
	}
	if err := source.AddMarker(name, &at); err != nil {
		if errors.Is(err, daw.ErrMarkerExists) {
			return failure("marker_exists", "A marker already sits at that position. Pick another bar or tick.")
		}
		return failure("daw_command_failed", err.Error())
	}
	markers, err := source.Markers(readTimeout)
	confirmed := err == nil && slices.ContainsFunc(markers, func(m daw.Marker) bool { return m.Name == name })
	t.recordWrite(ctx, undoEntry{
		Track: 0,
		Param: "marker:add",
		Value: name,
		restore: func(context.Context) bool {
			return source.RemoveMarkerAt(at) == nil
		},
	})
	return Result{Value: map[string]any{
		"action":    "add",
		"confirmed": confirmed,
		"undoable":  true,
		"ticks":     at,
		"bar":       daw.BarFromTicks(at, st.PPQ),
		"markers":   markers,
	}, UntrustedData: untrustedProjectDataNote}
}
