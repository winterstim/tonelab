package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/winterstim/tonelab/internal/codemode"
	"github.com/winterstim/tonelab/internal/daw"
)

// MCPDefinitions returns the canonical DAW tool catalog shared by the MCP
// server and the Code Mode JavaScript sandbox.
func (t *Tools) MCPDefinitions() []Tool {
	trackProp := map[string]any{"type": "integer", "minimum": 1}
	fxProp := map[string]any{"type": "integer", "minimum": 1}
	paramEnum := []string{"volume", "pan", "mute", "solo"}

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

	definitions = append(definitions,
		Tool{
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
		Tool{
			Name:        "set_param",
			Effect:      Changes,
			Description: "Set volume using value (0 to 1) or db (-100 to +5.6). For decibels pass db directly. FL uses a nonlinear fader, so do not convert decibels yourself. Set pan using value (0 to 1, center 0.5) or percent (-100 to +100, center 0). Mute and solo use booleans.",
			ReturnType:  "{ track: number; param: string; requested: number | boolean; confirmed?: number | boolean; read_back?: { value: number; db: number; db_estimated?: boolean }; note?: string }",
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
	)

	if _, ok := t.daw.(fxer); ok {
		definitions = append(definitions, Tool{
			Name:        "list_fx",
			Description: "List effects by number and name. Use list_plugin_params to list their parameters.",
			Effect:      Reads,
			ReturnType:  "{ fx: Array<{ fx_id: number; name: string; param_count: number }>; note?: string }",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"track_id": trackProp},
				"required":   []string{"track_id"},
			},
		})
		definitions = append(definitions,
			Tool{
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
			Tool{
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
			Tool{
				Name:        "set_plugin_param",
				Description: "Set a plugin parameter by exact name to a normalized value from 0 to 1. \"Set Size to half\" or \"Decay to 70%\" names the target value (0.5, 0.7), not a fraction of the current one.",
				Effect:      Changes,
				ReturnType:  "{ track: number; fx_id: number; fx_name: string; param_id: number; name: string; requested: number; confirmed?: number; note?: string }",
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
		)

	}
	if _, err := daw.FindParameter(t.daw, "send"); err == nil {
		definitions = append(definitions, sendDefinitions()...)
	}

	definitions = append(definitions,
		Tool{
			Name:        "transport_state",
			Description: "Read whether FL Studio is playing and the normalized song position.",
			Effect:      Reads,
			ReturnType:  "{ playing: boolean; position: number }",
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

func (t *Tools) callMCPParam(ctx context.Context, name string, args json.RawMessage) Result {
	var v struct {
		Track   int      `json:"track_id"`
		Name    string   `json:"param_name"`
		Value   any      `json:"value"`
		DB      *float64 `json:"db"`
		Percent *float64 `json:"percent"`
	}
	if json.Unmarshal(args, &v) != nil || v.Track < 1 || (v.Name != "volume" && v.Name != "pan" && v.Name != "mute" && v.Name != "solo") {
		return failure("invalid_arguments", "A positive track_id and volume, pan, mute or solo parameter are required.")
	}
	if name == "set_param" {
		if v.DB != nil || v.Percent != nil {
			if v.Value != nil || (v.DB != nil && v.Percent != nil) {
				return failure("invalid_arguments", "Specify exactly one of value, db, or percent.")
			}
			if v.DB != nil && v.Name == "volume" {
				normalized, err := daw.VolumeFromDB(*v.DB)
				if err != nil {
					return failure("invalid_arguments", "Volume dB must be between -100 and +5.6.")
				}
				v.Value = normalized
			} else if v.Percent != nil && v.Name == "pan" && *v.Percent >= -100 && *v.Percent <= 100 {
				v.Value = (*v.Percent + 100) / 200
			} else {
				return failure("invalid_arguments", "Use db for volume or percent from -100 to 100 for pan.")
			}
			args, _ = json.Marshal(map[string]any{"track_id": v.Track, "param_name": v.Name, "value": v.Value, "db": v.DB})
		}
		switch v.Name {
		case "volume", "pan":
			value, ok := v.Value.(float64)
			if !ok || value < 0 || value > 1 {
				return failure("invalid_arguments", "Value must be a number from 0 to 1.")
			}
		default:
			if _, ok := v.Value.(bool); !ok {
				return failure("invalid_arguments", "Value must be a boolean.")
			}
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
		if db, err := source.ReadVolumeDB(v.Track, time.Second); err == nil {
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

func (t *Tools) callPluginParam(ctx context.Context, name string, args json.RawMessage) Result {
	var v struct {
		Track int      `json:"track_id"`
		FX    int      `json:"fx_id"`
		Name  string   `json:"name"`
		Value *float64 `json:"value"`
	}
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
	var plugin *daw.FX
	for i := range chain {
		if chain[i].Number == v.FX {
			plugin = &chain[i]
			break
		}
	}
	if plugin == nil {
		return failure("unknown_plugin", "Plugin not found.")
	}
	if name == "list_plugin_params" {
		params := make([]daw.FXParam, len(plugin.Params))
		for i, p := range plugin.Params {
			p.Name = asName(p.Name)
			params[i] = p
		}
		return paginate(args, params)
	}
	var param *daw.FXParam
	for i := range plugin.Params {
		if plugin.Params[i].Name == v.Name {
			if param != nil {
				return failure("ambiguous_parameter", "More than one parameter has that name.")
			}
			param = &plugin.Params[i]
		}
	}
	if param == nil {
		// Also match against the sanitized parameter name returned by list_plugin_params.
		for i := range plugin.Params {
			if asName(plugin.Params[i].Name) == v.Name {
				if param != nil {
					return failure("ambiguous_parameter", "More than one parameter has that name.")
				}
				param = &plugin.Params[i]
			}
		}
	}
	if param == nil {
		return failure("unknown_parameter", "Parameter not found.")
	}
	if name == "get_plugin_param" {
		value, err := source.ReadFXParam(v.Track, v.FX, param.Number, readTimeout)
		if err != nil {
			return failure("value_unknown", err.Error())
		}
		return Result{Value: value}
	}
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
		deadline := time.Now().Add(confirmTimeout)
		for time.Now().Before(deadline) && ctx.Err() == nil {
			state, err := source.TransportState(time.Until(deadline))
			if err != nil {
				result["note"] = err.Error()
				break
			}
			result["state"] = state
			if state.Playing == (name == "play") {
				result["confirmed"] = true
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	return Result{Value: result}
}

// ToCodeModeDefs converts canonical agent Tool definitions to codemode.ToolDef.
func ToCodeModeDefs(defs []Tool) []codemode.ToolDef {
	out := make([]codemode.ToolDef, 0, len(defs))
	for _, d := range defs {
		effect := "reads"
		switch d.Effect {
		case Changes:
			effect = "changes"
		case Reverts:
			effect = "reverts"
		}
		out = append(out, codemode.ToolDef{
			Name:        d.Name,
			Description: d.Description,
			InputSchema: d.InputSchema,
			Effect:      effect,
			ReturnType:  d.ReturnType,
		})
	}
	return out
}

// APIDeclaration returns the TypeScript-style `daw` API declaration generated
// from MCPDefinitions.
func (t *Tools) APIDeclaration() string {
	return codemode.APIDeclaration(ToCodeModeDefs(t.MCPDefinitions()))
}

// RunScriptDefinition returns the tool definition for `run_script` with the
// generated JS API declaration embedded in its description.
func (t *Tools) RunScriptDefinition() Tool {
	return Tool{
		Name:   "run_script",
		Effect: Changes,
		Description: "Execute a JavaScript program in a sandboxed runtime using the global `daw` object to inspect and update the DAW in one turn.\n\n" +
			t.APIDeclaration(),
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"script": map[string]any{"type": "string"},
			},
			"required": []string{"script"},
		},
	}
}

// RunScript runs a JavaScript program inside the codemode sandbox against this
// Tools instance.
func (t *Tools) RunScript(ctx context.Context, args json.RawMessage) Result {
	var req struct {
		Script string `json:"script"`
	}
	if json.Unmarshal(args, &req) != nil || strings.TrimSpace(req.Script) == "" {
		return invalidArguments("script must be a non-empty string.")
	}
	ctx = context.WithValue(GroupWrites(ctx), atomicScriptKey{}, true)
	group := ctx.Value(journalKey{}).(*undoGroup)
	var failed *codemode.ToolError
	step := 0
	progress, _ := ctx.Value(scriptProgressKey{}).(func(int, string))

	defs := ToCodeModeDefs(t.MCPDefinitions())
	invoker := func(callCtx context.Context, name string, callArgs json.RawMessage) codemode.ToolResult {
		if failed != nil {
			return codemode.ToolResult{Error: failed}
		}
		if !t.dryRun && (name == "undo" || name == "play" || name == "stop") {
			failed = &codemode.ToolError{Code: "not_atomic", Message: "Call this tool separately from run_script."}
			return codemode.ToolResult{Error: failed}
		}
		if err := callCtx.Err(); err != nil {
			return codemode.ToolResult{Error: &codemode.ToolError{Code: "stopped", Message: err.Error()}}
		}
		r := t.CallMCP(callCtx, name, callArgs)
		step++
		if progress != nil {
			progress(step, name)
		}
		out := codemode.ToolResult{Value: r.Value}
		if r.Error != nil {
			out.Error = &codemode.ToolError{Code: r.Error.Code, Message: r.Error.Message}
		}
		if ch := changeOf(r.Value); ch != nil {
			if ch.Confirmed == nil && !t.dryRun {
				out.Error = &codemode.ToolError{Code: "unverified_write", Message: "The DAW did not confirm the write."}
			}
			out.Change = &codemode.Change{
				Track:     ch.Track,
				Param:     ch.Param,
				Requested: ch.Requested,
				Confirmed: ch.Confirmed,
				Note:      ch.Note,
			}
		}
		failed = out.Error
		return out
	}

	scriptRes := codemode.Execute(ctx, defs, invoker, nil, req.Script, codemode.Options{})
	scriptRes.UndoGrouped = true
	scriptRes.UndoNote = ""
	if scriptRes.Error == nil {
		scriptRes.Error = failed
	}
	if scriptRes.Error == nil && ctx.Err() != nil {
		scriptRes.Error = &codemode.ToolError{Code: "stopped", Message: ctx.Err().Error()}
	}
	if scriptRes.Error != nil {
		journal := t.journalFor(ctx)
		journal.mu.Lock()
		last := len(journal.groups)
		hasWrites := last > 0 && journal.groups[last-1] == group
		journal.mu.Unlock()
		if hasWrites {
			rollback, _ := t.undoRecorded(context.WithoutCancel(ctx))
			scriptRes.Rollback = rollback.Value
		}
	}
	if err := logScript(req.Script, scriptRes); err != nil {
		log.Printf("[tonelab] script log: %v", err)
	}

	if scriptRes.Error != nil {
		return Result{
			Value: scriptRes,
			Error: &Error{Code: scriptRes.Error.Code, Message: scriptRes.Error.Message},
		}
	}
	res := Result{Value: scriptRes}
	if scriptRes.DAWCalls > 0 {
		res.UntrustedData = untrustedProjectDataNote
	}
	return res
}

type scriptProgressKey struct{}

// WithScriptProgress registers a callback for completed script steps.
func WithScriptProgress(ctx context.Context, fn func(int, string)) context.Context {
	return context.WithValue(ctx, scriptProgressKey{}, fn)
}

type atomicScriptKey struct{}
