package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"github.com/winterstim/tonelab/internal/daw"
)

type mixerExtraReadArgs struct {
	Action string `json:"action"`
	Track  int    `json:"track_id"`
}

type mixerExtraWriteArgs struct {
	Action    string   `json:"action"`
	Track     int      `json:"track_id"`
	Name      *string  `json:"name"`
	Color     *string  `json:"color"`
	Enabled   *bool    `json:"enabled"`
	Value     *float64 `json:"value"`
	Band      int      `json:"band"`
	Gain      *float64 `json:"gain"`
	Frequency *float64 `json:"frequency"`
	Bandwidth *float64 `json:"bandwidth"`
	GainDB    *float64 `json:"gain_db"`
	FreqHz    *float64 `json:"frequency_hz"`
	Channel   int      `json:"channel_id"`
}

func mixerExtraDefinitions(trackProp map[string]any) []Tool {
	return []Tool{
		{
			Name:        "mixer_read",
			Description: "Read extended mixer track info (name, color, armed, stereo_sep, polarity, swap_channels, slots_enabled) or 3-band EQ settings.",
			Effect:      Reads,
			ReturnType:  `MixerTrackInfo | Array<MixerEQBand>`,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action":   map[string]any{"type": "string", "enum": []string{"details", "eq"}},
					"track_id": trackProp,
				},
				"required": []string{"action", "track_id"},
			},
		},
		{
			Name:        "mixer_extra",
			Description: "Edit mixer track metadata, stereo separation (-1..1), polarity, L/R swap, arm, FX slots bypass, 3-band EQ (bands 1..3), or channel link.",
			Effect:      Changes,
			ReturnType:  `{ track_id: number; action: string; confirmed: boolean; undoable: boolean; read_back?: unknown }`,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action": map[string]any{
						"type": "string",
						"enum": []string{"rename", "color", "armed", "stereo_sep", "polarity", "swap_channels", "slots_enabled", "eq", "link_channel"},
					},
					"track_id":     trackProp,
					"name":         map[string]any{"type": "string"},
					"color":        map[string]any{"type": "string", "description": "Hex color as #RRGGBB"},
					"enabled":      map[string]any{"type": "boolean"},
					"value":        map[string]any{"type": "number", "minimum": -1, "maximum": 1},
					"band":         map[string]any{"type": "integer", "minimum": 1, "maximum": 3},
					"gain":         map[string]any{"type": "number", "minimum": 0, "maximum": 1},
					"frequency":    map[string]any{"type": "number", "minimum": 0, "maximum": 1},
					"bandwidth":    map[string]any{"type": "number", "minimum": 0, "maximum": 1},
					"gain_db":      map[string]any{"type": "number", "minimum": -18, "maximum": 18, "description": "EQ band gain in dB"},
					"frequency_hz": map[string]any{"type": "number", "minimum": 20, "maximum": 20000, "description": "EQ band frequency in Hz"},
					"channel_id":   map[string]any{"type": "integer", "minimum": 1},
				},
				"required": []string{"action", "track_id"},
			},
		},
	}
}

func (t *Tools) callMixerExtraRead(args json.RawMessage) Result {
	source, ok := t.daw.(daw.MixerExtraClient)
	if !ok {
		return failure("not_supported", "Extended mixer access is unavailable.")
	}
	var v mixerExtraReadArgs
	if json.Unmarshal(args, &v) != nil || v.Track < 1 {
		return invalidArguments("Valid action and track_id >= 1 are required.")
	}
	switch v.Action {
	case "details":
		info, err := source.MixerTrackInfo(v.Track, readTimeout)
		if err != nil {
			return failure("daw_command_failed", err.Error())
		}
		return Result{Value: info, UntrustedData: untrustedProjectDataNote}
	case "eq":
		bands, err := source.MixerEQ(v.Track, readTimeout)
		if err != nil {
			return failure("daw_command_failed", err.Error())
		}
		return Result{Value: bands}
	default:
		return invalidArguments("Unknown mixer_read action.")
	}
}

func (t *Tools) callMixerExtraWrite(ctx context.Context, args json.RawMessage) Result {
	source, ok := t.daw.(daw.MixerExtraClient)
	if !ok {
		return failure("not_supported", "Extended mixer access is unavailable.")
	}
	var v mixerExtraWriteArgs
	if json.Unmarshal(args, &v) != nil || v.Track < 1 {
		return invalidArguments("Valid action and track_id >= 1 are required.")
	}
	if errRes := t.guardUnnamedTrack(ctx, v.Track); errRes != nil {
		return *errRes
	}
	switch v.Action {
	case "eq":
		return t.callMixerEQWrite(ctx, source, v)
	case "link_channel":
		return t.callMixerLinkWrite(ctx, source, v)
	default:
		return t.callMixerInfoWrite(ctx, source, v)
	}
}

func (t *Tools) callMixerEQWrite(ctx context.Context, source daw.MixerExtraClient, v mixerExtraWriteArgs) Result {
	if res := validateEQArgs(v); res != nil {
		return *res
	}
	if t.dryRun {
		return Result{Value: Planned{Description: fmt.Sprintf("update track %d EQ band %d", v.Track, v.Band)}}
	}
	priorBands, err := source.MixerEQ(v.Track, readTimeout)
	if err != nil || v.Band > len(priorBands) {
		return failure("value_unknown", fmt.Sprintf("cannot read EQ band %d: %v", v.Band, err))
	}
	oldBand := priorBands[v.Band-1]
	if err := applyEQ(source, v); err != nil {
		return failure("daw_command_failed", err.Error())
	}
	afterBands, err := source.MixerEQ(v.Track, confirmTimeout)
	confirmed := err == nil && v.Band <= len(afterBands) && eqMatches(afterBands[v.Band-1], v)
	t.recordWrite(ctx, undoEntry{
		Track: v.Track,
		Param: fmt.Sprintf("mixer:%d:eq:%d", v.Track, v.Band),
		Value: oldBand,
		restore: func(context.Context) bool {
			g, f, b := oldBand.Gain, oldBand.Frequency, oldBand.Bandwidth
			return source.SetMixerEQ(v.Track, v.Band, &g, &f, &b) == nil
		},
	})
	return Result{Value: map[string]any{"track_id": v.Track, "action": "eq", "confirmed": confirmed, "undoable": true, "read_back": afterBands}}
}

func validateEQArgs(v mixerExtraWriteArgs) *Result {
	if v.Band < 1 || v.Band > 3 {
		res := invalidArguments("EQ band must be between 1 and 3.")
		return &res
	}
	if v.Gain == nil && v.Frequency == nil && v.Bandwidth == nil && v.GainDB == nil && v.FreqHz == nil {
		res := invalidArguments("Specify at least one of gain_db, frequency_hz, gain, frequency, or bandwidth.")
		return &res
	}
	if (v.Gain != nil && v.GainDB != nil) || (v.Frequency != nil && v.FreqHz != nil) {
		res := invalidArguments("Use either the dB/Hz field or the 0..1 field for each EQ value, not both.")
		return &res
	}
	if res := validateEQUnits(v); res != nil {
		return res
	}
	for _, ptr := range []*float64{v.Gain, v.Frequency, v.Bandwidth} {
		if ptr != nil && (*ptr < 0 || *ptr > 1 || math.IsNaN(*ptr)) {
			res := invalidArguments("EQ values must be between 0 and 1.")
			return &res
		}
	}
	return nil
}

func validateEQUnits(v mixerExtraWriteArgs) *Result {
	if v.GainDB != nil && (*v.GainDB < -18 || *v.GainDB > 18) {
		res := invalidArguments("gain_db must be between -18 and 18.")
		return &res
	}
	if v.FreqHz != nil && (*v.FreqHz < 20 || *v.FreqHz > 20000) {
		res := invalidArguments("frequency_hz must be between 20 and 20000.")
		return &res
	}
	return nil
}

func applyEQ(source daw.MixerExtraClient, v mixerExtraWriteArgs) error {
	if v.Gain != nil || v.Frequency != nil || v.Bandwidth != nil {
		if err := source.SetMixerEQ(v.Track, v.Band, v.Gain, v.Frequency, v.Bandwidth); err != nil {
			return err
		}
	}
	if v.GainDB != nil || v.FreqHz != nil {
		return source.SetMixerEQUnits(v.Track, v.Band, v.GainDB, v.FreqHz)
	}
	return nil
}

func eqMatches(got daw.MixerEQBand, v mixerExtraWriteArgs) bool {
	if v.Gain != nil && absDiff(got.Gain, *v.Gain) > 0.02 {
		return false
	}
	if v.Frequency != nil && absDiff(got.Frequency, *v.Frequency) > 0.02 {
		return false
	}
	if v.Bandwidth != nil && absDiff(got.Bandwidth, *v.Bandwidth) > 0.02 {
		return false
	}
	if v.GainDB != nil && absDiff(got.GainDB, *v.GainDB) > 0.2 {
		return false
	}
	if v.FreqHz != nil && absDiff(got.FrequencyHz, *v.FreqHz) > *v.FreqHz*0.01 {
		return false
	}
	return true
}

func (t *Tools) callMixerLinkWrite(ctx context.Context, source daw.MixerExtraClient, v mixerExtraWriteArgs) Result {
	if v.Channel < 1 {
		return invalidArguments("channel_id >= 1 is required.")
	}
	if errRes := t.guardUnnamedChannel(ctx, v.Channel); errRes != nil {
		return *errRes
	}
	if t.dryRun {
		return Result{Value: Planned{Description: fmt.Sprintf("link channel %d to mixer track %d", v.Channel, v.Track)}}
	}
	chClient, hasCh := t.daw.(daw.ChannelClient)
	var oldTarget int
	canUndo := false
	if hasCh {
		if ch, err := chClient.Channel(v.Channel, readTimeout); err == nil {
			oldTarget = ch.TargetTrack
			canUndo = true
		}
	}
	if err := source.LinkTrackToChannel(v.Track, v.Channel); err != nil {
		return failure("daw_command_failed", err.Error())
	}
	confirmed := true
	var readBack any
	if hasCh {
		if ch, err := chClient.Channel(v.Channel, confirmTimeout); err == nil {
			readBack = ch
			confirmed = ch.TargetTrack == v.Track
		}
	}
	if canUndo {
		t.recordWrite(ctx, undoEntry{
			Track: v.Track,
			Param: fmt.Sprintf("mixer:%d:link_channel:%d", v.Track, v.Channel),
			Value: oldTarget,
			restore: func(context.Context) bool {
				return chClient.SetChannelTargetTrack(v.Channel, oldTarget) == nil
			},
		})
	}
	return Result{Value: map[string]any{"track_id": v.Track, "action": "link_channel", "confirmed": confirmed, "undoable": canUndo, "read_back": readBack}, UntrustedData: untrustedProjectDataNote}
}

func (t *Tools) callMixerInfoWrite(ctx context.Context, source daw.MixerExtraClient, v mixerExtraWriteArgs) Result {
	spec, errRes := prepareMixerExtraSpec(v)
	if errRes != nil {
		return *errRes
	}
	if t.dryRun {
		return Result{Value: Planned{Description: fmt.Sprintf("%s on track %d", v.Action, v.Track)}}
	}
	prior, err := source.MixerTrackInfo(v.Track, readTimeout)
	if err != nil {
		return failure("value_unknown", err.Error())
	}
	if err := spec.apply(source); err != nil {
		return failure("daw_command_failed", err.Error())
	}
	after, err := source.MixerTrackInfo(v.Track, confirmTimeout)
	confirmed := err == nil && spec.matches(after)
	t.recordWrite(ctx, undoEntry{
		Track: v.Track,
		Param: fmt.Sprintf("mixer:%d:%s", v.Track, v.Action),
		Value: spec.oldValue(prior),
		restore: func(context.Context) bool {
			return spec.restore(source, prior)
		},
	})
	return Result{Value: map[string]any{"track_id": v.Track, "action": v.Action, "confirmed": confirmed, "undoable": true, "read_back": after}, UntrustedData: untrustedProjectDataNote}
}

type mixerInfoSpec struct {
	apply    func(daw.MixerExtraClient) error
	matches  func(daw.MixerTrackInfo) bool
	oldValue func(daw.MixerTrackInfo) any
	restore  func(daw.MixerExtraClient, daw.MixerTrackInfo) bool
}

func prepareMixerExtraSpec(v mixerExtraWriteArgs) (mixerInfoSpec, *Result) {
	switch v.Action {
	case "rename":
		if v.Name == nil {
			res := invalidArguments("name is required.")
			return mixerInfoSpec{}, &res
		}
		name := *v.Name
		return mixerInfoSpec{
			apply:    func(c daw.MixerExtraClient) error { return c.SetTrackName(v.Track, name) },
			matches:  func(m daw.MixerTrackInfo) bool { return name == "" || m.Name == name },
			oldValue: func(m daw.MixerTrackInfo) any { return m.Name },
			restore: func(c daw.MixerExtraClient, old daw.MixerTrackInfo) bool {
				return c.SetTrackName(v.Track, old.Name) == nil
			},
		}, nil
	case "color":
		hex, errRes := normalizeHexColorArg(v.Color)
		if errRes != nil {
			return mixerInfoSpec{}, errRes
		}
		return mixerInfoSpec{
			apply:    func(c daw.MixerExtraClient) error { return c.SetTrackColor(v.Track, hex) },
			matches:  func(m daw.MixerTrackInfo) bool { return strings.EqualFold(m.Color, hex) },
			oldValue: func(m daw.MixerTrackInfo) any { return m.Color },
			restore: func(c daw.MixerExtraClient, old daw.MixerTrackInfo) bool {
				return c.SetTrackColor(v.Track, old.Color) == nil
			},
		}, nil
	case "stereo_sep":
		if v.Value == nil || *v.Value < -1 || *v.Value > 1 || math.IsNaN(*v.Value) {
			res := invalidArguments("stereo_sep value must be between -1 and 1.")
			return mixerInfoSpec{}, &res
		}
		val := *v.Value
		return mixerInfoSpec{
			apply:    func(c daw.MixerExtraClient) error { return c.SetTrackStereoSep(v.Track, val) },
			matches:  func(m daw.MixerTrackInfo) bool { return absDiff(m.StereoSep, val) <= 0.02 },
			oldValue: func(m daw.MixerTrackInfo) any { return m.StereoSep },
			restore: func(c daw.MixerExtraClient, old daw.MixerTrackInfo) bool {
				return c.SetTrackStereoSep(v.Track, old.StereoSep) == nil
			},
		}, nil
	case "armed", "polarity", "swap_channels", "slots_enabled":
		return prepareMixerBoolSpec(v)
	default:
		res := invalidArguments("Unknown mixer_extra action.")
		return mixerInfoSpec{}, &res
	}
}

func prepareMixerBoolSpec(v mixerExtraWriteArgs) (mixerInfoSpec, *Result) {
	if v.Enabled == nil {
		res := invalidArguments("enabled boolean is required.")
		return mixerInfoSpec{}, &res
	}
	on := *v.Enabled
	switch v.Action {
	case "armed":
		return mixerInfoSpec{
			apply:    func(c daw.MixerExtraClient) error { return c.SetTrackArmed(v.Track, on) },
			matches:  func(m daw.MixerTrackInfo) bool { return m.Armed == on },
			oldValue: func(m daw.MixerTrackInfo) any { return m.Armed },
			restore: func(c daw.MixerExtraClient, old daw.MixerTrackInfo) bool {
				return c.SetTrackArmed(v.Track, old.Armed) == nil
			},
		}, nil
	case "polarity":
		return mixerInfoSpec{
			apply:    func(c daw.MixerExtraClient) error { return c.SetTrackPolarity(v.Track, on) },
			matches:  func(m daw.MixerTrackInfo) bool { return m.PolarityReversed == on },
			oldValue: func(m daw.MixerTrackInfo) any { return m.PolarityReversed },
			restore: func(c daw.MixerExtraClient, old daw.MixerTrackInfo) bool {
				return c.SetTrackPolarity(v.Track, old.PolarityReversed) == nil
			},
		}, nil
	case "swap_channels":
		return mixerInfoSpec{
			apply:    func(c daw.MixerExtraClient) error { return c.SetTrackSwapChannels(v.Track, on) },
			matches:  func(m daw.MixerTrackInfo) bool { return m.SwapChannels == on },
			oldValue: func(m daw.MixerTrackInfo) any { return m.SwapChannels },
			restore: func(c daw.MixerExtraClient, old daw.MixerTrackInfo) bool {
				return c.SetTrackSwapChannels(v.Track, old.SwapChannels) == nil
			},
		}, nil
	default:
		return mixerInfoSpec{
			apply:    func(c daw.MixerExtraClient) error { return c.SetTrackSlotsEnabled(v.Track, on) },
			matches:  func(m daw.MixerTrackInfo) bool { return m.SlotsEnabled == on },
			oldValue: func(m daw.MixerTrackInfo) any { return m.SlotsEnabled },
			restore: func(c daw.MixerExtraClient, old daw.MixerTrackInfo) bool {
				return c.SetTrackSlotsEnabled(v.Track, old.SlotsEnabled) == nil
			},
		}, nil
	}
}
