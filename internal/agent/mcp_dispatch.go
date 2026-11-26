package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/winterstim/tonelab/internal/daw"
)

// CallMCP executes one canonical DAW tool from MCPDefinitions, preserving
// read-back confirmation, unit coercion, and undo journaling on all writes.
func (t *Tools) CallMCP(ctx context.Context, name string, args json.RawMessage) Result {
	if len(args) == 0 {
		args = json.RawMessage(`{}`)
	}
	return t.runWithSpan(ctx, name, args, func(ctx context.Context) Result {
		if errRes := t.validateMCPTargets(name, args); errRes != nil {
			return *errRes
		}
		switch name {
		case "list_tracks":
			result := t.listTracks()
			if tracks, ok := result.Value.([]daw.Track); ok {
				return paginate(args, tracks)
			}
			return result
		case "get_param", "set_param":
			return t.callMCPParam(ctx, name, args)
		case "list_fx":
			return t.listFX(args)
		case "list_plugin_params", "get_plugin_param", "set_plugin_param":
			return t.callPluginParam(ctx, name, args)
		case "get_send_level", "set_send_level", "remove_send":
			return t.sendLevel(ctx, name, args)
		case "transport_state", "play", "stop":
			return t.callTransport(ctx, name)
		case "channel_read":
			return t.callChannelRead(args)
		case "channel":
			return t.callChannelWrite(ctx, args)
		case "pattern_read":
			return t.callPatternRead(args)
		case "pattern":
			return t.callPatternWrite(ctx, args)
		case "playlist_read":
			return t.callPlaylistRead(args)
		case "playlist_track":
			return t.callPlaylistWrite(ctx, args)
		case "marker_read":
			return t.callMarkerRead(args)
		case "marker":
			return t.callMarkerWrite(ctx, args)
		case "transport":
			return t.callTransportControl(ctx, args)
		case "mixer_read":
			return t.callMixerExtraRead(args)
		case "mixer_extra":
			return t.callMixerExtraWrite(ctx, args)
		case "plugin_info":
			return t.callPluginInfo(args)
		case "plugin_control":
			return t.callPluginControlWrite(ctx, args)
		case "window_read":
			return t.callWindowRead(args)
		case "window":
			return t.callWindowWrite(args)
		case "undo":
			return t.undo(ctx)
		default:
			return failure("unknown_tool", fmt.Sprintf("There is no tool called %q.", name))
		}
	})
}

func (t *Tools) validateMCPTargets(name string, args json.RawMessage) *Result {
	switch name {
	case "set_param", "set_plugin_param", "set_send_level", "remove_send":
	default:
		return nil
	}
	var targets struct {
		Track       int `json:"track_id"`
		Destination int `json:"destination"`
	}
	if json.Unmarshal(args, &targets) != nil || targets.Track <= 0 {
		return nil
	}
	lister, ok := t.daw.(lister)
	if !ok {
		return nil
	}
	tracks, err := lister.Tracks(readTimeout)
	if err != nil {
		res := failure("daw_command_failed", err.Error())
		return &res
	}
	ids := map[int]bool{}
	maxID := 0
	for _, track := range tracks {
		ids[track.Number] = true
		maxID = max(maxID, track.Number)
	}
	if !ids[targets.Track] || (targets.Destination > 0 && !ids[targets.Destination]) {
		res := failure("unknown_track", fmt.Sprintf("Track does not exist. Valid insert IDs: 1 through %d.", maxID))
		return &res
	}
	return nil
}

type mixerArgs struct {
	Track   int      `json:"track_id"`
	Name    string   `json:"param_name"`
	Value   any      `json:"value"`
	DB      *float64 `json:"db"`
	Percent *float64 `json:"percent"`
}

func (t *Tools) callMCPParam(ctx context.Context, name string, args json.RawMessage) Result {
	var v mixerArgs
	if json.Unmarshal(args, &v) != nil || v.Track < 1 || (v.Name != "volume" && v.Name != "pan" && v.Name != "mute" && v.Name != "solo") {
		return failure("invalid_arguments", "A positive track_id and volume, pan, mute or solo parameter are required.")
	}
	if name == "set_param" {
		var rejected *Result
		args, rejected = normalizeMixerWrite(v, args)
		if rejected != nil {
			return *rejected
		}
	}

	var result Result
	if name == "set_param" {
		result = t.setParam(ctx, args)
	} else {
		result = t.getParam(args)
	}
	if result.Error != nil || v.Name != "volume" {
		return result
	}

	return t.volumeReadback(v.Track, result)
}

func normalizeMixerWrite(v mixerArgs, args json.RawMessage) (json.RawMessage, *Result) {
	if v.DB != nil || v.Percent != nil {
		if rejected := convertMixerUnits(&v); rejected != nil {
			return nil, rejected
		}
		encoded, err := json.Marshal(map[string]any{"track_id": v.Track, "param_name": v.Name, "value": v.Value, "db": v.DB})
		if err != nil {
			return nil, rejectedMixerValue(err.Error())
		}
		args = encoded
	}
	switch v.Name {
	case "volume", "pan":
		value, ok := v.Value.(float64)
		if !ok || value < 0 || value > 1 {
			return nil, rejectedMixerValue("Value must be a number from 0 to 1.")
		}
	default:
		if _, ok := v.Value.(bool); !ok {
			return nil, rejectedMixerValue("Value must be a boolean.")
		}
	}
	return args, nil
}

func convertMixerUnits(v *mixerArgs) *Result {
	if v.Value != nil || (v.DB != nil && v.Percent != nil) {
		return rejectedMixerValue("Specify exactly one of value, db, or percent.")
	}
	switch {
	case v.DB != nil && v.Name == "volume":
		normalized, err := daw.VolumeFromDB(*v.DB)
		if err != nil {
			return rejectedMixerValue("Volume dB must be between -100 and +5.6.")
		}
		v.Value = normalized
	case v.Percent != nil && v.Name == "pan" && *v.Percent >= -100 && *v.Percent <= 100:
		v.Value = (*v.Percent + 100) / 200
	default:
		return rejectedMixerValue("Use db for volume or percent from -100 to 100 for pan.")
	}
	return nil
}

func rejectedMixerValue(message string) *Result {
	rejected := invalidArguments(message)
	return &rejected
}

func (t *Tools) volumeReadback(track int, result Result) Result {
	value, ok := result.Value.(float64)
	applied, isSet := result.Value.(Applied)
	if isSet {
		value, ok = applied.Confirmed.(float64)
	}
	if !ok {
		return result
	}
	reading := map[string]any{"value": value, "db": daw.VolumeDB(value), "db_estimated": true}
	if source, ok := t.daw.(interface {
		ReadVolumeDB(int, time.Duration) (float64, error)
	}); ok {
		if db, err := source.ReadVolumeDB(track, time.Second); err == nil {
			reading["db"] = db
			delete(reading, "db_estimated")
		}
	}
	if isSet {
		applied.ReadBack = reading
		return Result{Value: applied}
	}
	return Result{Value: reading}
}

type pluginArgs struct {
	Track int      `json:"track_id"`
	FX    int      `json:"fx_id"`
	Name  string   `json:"name"`
	Value *float64 `json:"value"`
}

func (t *Tools) callPluginParam(ctx context.Context, name string, args json.RawMessage) Result {
	var v pluginArgs
	if json.Unmarshal(args, &v) != nil || v.Track < 1 || v.FX < 1 || (name != "list_plugin_params" && strings.TrimSpace(v.Name) == "") || (name == "set_plugin_param" && (v.Value == nil || *v.Value < 0 || *v.Value > 1)) {
		return failure("invalid_arguments", "Invalid track, plugin, parameter name or value.")
	}
	source, ok := t.daw.(fxer)
	if !ok {
		return failure("not_supported", "Plugin access is unavailable.")
	}
	chain, err := source.FXChain(v.Track, chainTimeout)
	if err != nil {
		return failure("daw_command_failed", err.Error())
	}
	plugin := pluginAt(chain, v.FX)
	if plugin == nil {
		return failure("unknown_plugin", "Plugin not found.")
	}
	if name == "list_plugin_params" {
		return paginate(args, pluginParameterNames(plugin.Params))
	}
	param, rejected := lookupPluginParam(plugin.Params, v.Name)
	if rejected != nil {
		return *rejected
	}
	if name == "get_plugin_param" {
		value, err := source.ReadFXParam(v.Track, v.FX, param.Number, readTimeout)
		if err != nil {
			return failure("value_unknown", err.Error())
		}
		return Result{Value: value}
	}
	return t.writeMCPPluginParam(ctx, source, v, plugin, param)
}

func pluginAt(chain []daw.FX, number int) *daw.FX {
	for i := range chain {
		if chain[i].Number == number {
			return &chain[i]
		}
	}
	return nil
}

func pluginParameterNames(params []daw.FXParam) []daw.FXParam {
	out := make([]daw.FXParam, len(params))
	for i, param := range params {
		param.Name = asName(param.Name)
		out[i] = param
	}
	return out
}

func lookupPluginParam(params []daw.FXParam, name string) (*daw.FXParam, *Result) {
	// Try the DAW's exact name first, then the name shown by list_plugin_params.
	for _, displayName := range []func(string) string{func(name string) string { return name }, asName} {
		var match *daw.FXParam
		for i := range params {
			if displayName(params[i].Name) != name {
				continue
			}
			if match != nil {
				rejected := failure("ambiguous_parameter", "More than one parameter has that name.")
				return nil, &rejected
			}
			match = &params[i]
		}
		if match != nil {
			return match, nil
		}
	}
	rejected := failure("unknown_parameter", "Parameter not found.")
	return nil, &rejected
}

func (t *Tools) writeMCPPluginParam(ctx context.Context, source fxer, v pluginArgs, plugin *daw.FX, param *daw.FXParam) Result {
	if errRes := t.guardUnnamedTrack(ctx, v.Track); errRes != nil {
		return *errRes
	}
	if t.dryRun {
		return Result{Value: Planned{
			Description: fmt.Sprintf("set %s on %s (track %d) to %v", quoteDAWData(param.Name), quoteDAWData(plugin.Name), v.Track, *v.Value),
		}}
	}
	safeFX := asName(plugin.Name)
	safeParam := asName(param.Name)
	if err := t.WriteFX(ctx, v.Track, v.FX, param.Number, safeParam, *v.Value); err != nil {
		return failure("daw_command_failed", err.Error())
	}
	applied := AppliedFX{Track: v.Track, FX: v.FX, FXName: safeFX, Param: param.Number, Name: safeParam, Requested: *v.Value}
	_, span := startReadbackSpan(ctx)
	confirmed, err := source.ConfirmFXParam(v.Track, v.FX, param.Number, confirmTimeout)
	span.End()
	if err != nil {
		applied.Note = "The DAW did not report this parameter back, so the change is unverified."
		return Result{Value: applied, UntrustedData: untrustedProjectDataNote}
	}
	applied.Confirmed = &confirmed
	return Result{Value: applied, UntrustedData: untrustedProjectDataNote}
}

func (t *Tools) callTransport(ctx context.Context, name string) Result {
	source, hasState := t.daw.(interface {
		TransportState(time.Duration) (daw.TransportState, error)
	})
	if name == "transport_state" {
		if !hasState {
			return failure("not_supported", "Transport state is unavailable.")
		}
		state, err := source.TransportState(time.Second)
		if err != nil {
			return failure("daw_command_failed", err.Error())
		}
		return Result{Value: state}
	}
	if t.dryRun {
		return Result{Value: Planned{Description: name + " playback"}}
	}
	var err error
	if name == "play" {
		err = t.daw.Play()
	} else {
		err = t.daw.Stop()
	}
	if err != nil {
		return failure("daw_command_failed", err.Error())
	}
	result := map[string]any{"requested": name, "confirmed": false}
	if hasState {
		confirmTransport(ctx, source.TransportState, name == "play", result)
	}
	return Result{Value: result}
}

func confirmTransport(ctx context.Context, readState func(time.Duration) (daw.TransportState, error), playing bool, result map[string]any) {
	deadline := time.Now().Add(confirmTimeout)
	for time.Now().Before(deadline) && ctx.Err() == nil {
		state, err := readState(time.Until(deadline))
		if err != nil {
			result["note"] = err.Error()
			break
		}
		result["state"] = state
		if state.Playing == playing {
			result["confirmed"] = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
}
