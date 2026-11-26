package daw

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// FXChain lists the loaded slots of a mixer track with their named
// parameters. FL numbers effects by slot and leaves gaps; the chain is
// numbered without them, and the slot each number stood for is kept for
// the reads and writes that follow. Parameter numbers are FL's own
// indices plus one, since the list is sparse: FL's wrapper for a
// third-party plugin reports every parameter nameless (measured on an
// Audio Unit reverb: values present, names empty) and appends a MIDI
// controller map, "MIDI CC #n" then "MIDI Channel n", to every wrapped
// plugin. A
// nameless parameter cannot be found by name, so it is left out, and the
// map is not the plugin's.
func (f *FLStudio) FXChain(track int, timeout time.Duration) ([]FX, error) {
	if err := validateTrack(track); err != nil {
		return nil, err
	}
	reply, err := f.ask(timeout, map[string]any{"op": "fx", "track": track})
	if err != nil {
		return nil, err
	}
	list, _ := reply["fx"].([]any)
	chain := make([]FX, 0, len(list))
	slots := make([]flSlot, 0, len(list))
	for _, item := range list {
		entry, _ := item.(map[string]any)
		slot, _ := numeric(entry["slot"])
		index, _ := numeric(entry["channel"])
		name, _ := entry["name"].(string)
		count, _ := numeric(entry["count"])
		at := flSlot{index: int(index), slot: int(slot)}
		params, err := f.namedParams(at, int(count), timeout)
		if err != nil {
			return nil, err
		}
		slots = append(slots, at)
		chain = append(chain, FX{Number: len(chain) + 1, Name: name, Params: params})
	}
	f.mu.Lock()
	f.slots[track] = slots
	f.mu.Unlock()
	return chain, nil
}

func (f *FLStudio) namedParams(at flSlot, count int, timeout time.Duration) ([]FXParam, error) {
	var params []FXParam
	for from := 0; from < count && len(params) < flMaxParams; from += flParamPage {
		reply, err := f.ask(timeout, map[string]any{"op": "params", "track": at.track(), "channel": at.index, "slot": at.slot, "from": from, "n": flParamPage})
		if err != nil {
			return nil, err
		}
		page, _ := reply["params"].([]any)
		for _, raw := range page {
			param, stop := decodeNamedParam(raw)
			if stop {
				return params, nil
			}
			if param.Name == "" {
				continue
			}
			params = append(params, param)
			if len(params) == flMaxParams {
				break
			}
		}
	}
	return params, nil
}

func decodeNamedParam(raw any) (FXParam, bool) {
	entry, _ := raw.([]any)
	if len(entry) < 3 {
		return FXParam{}, false
	}
	index, _ := numeric(entry[0])
	name, _ := entry[1].(string)
	readout, _ := entry[2].(string)
	if strings.TrimSpace(name) == "" {
		return FXParam{}, false
	}
	if strings.HasPrefix(name, "MIDI CC #") || strings.HasPrefix(name, "MIDI Channel ") {
		return FXParam{}, true
	}
	param := FXParam{Number: int(index) + 1, Name: name, Kind: KindOfText(readout)}
	if param.Kind == "switch" {
		param.Steps = 2
	}
	return param, false
}

func (f *FLStudio) slotOf(track, fx int) (flSlot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	slots := f.slots[track]
	if fx < 1 || fx > len(slots) {
		return flSlot{}, fmt.Errorf("%w: effect %d on track %d has not been enumerated", ErrInvalidFX, fx, track)
	}
	return slots[fx-1], nil
}

// track is what the script's track check wants: a mixer track for an
// effect. An instrument's channel is not one, so any valid track does.
func (s flSlot) track() int {
	if s.slot < 0 {
		return 0
	}
	return s.index
}

func (f *FLStudio) SetFXParam(track, fx, param int, value float64) error {
	if err := validateTrack(track); err != nil {
		return err
	}
	if fx < 1 || param < 1 {
		return ErrInvalidFX
	}
	if err := validateNormalized(value); err != nil {
		return err
	}
	at, err := f.slotOf(track, fx)
	if err != nil {
		return err
	}
	_, err = f.ask(flReplyTimeout, map[string]any{"op": "fxset", "track": at.track(), "channel": at.index, "slot": at.slot, "param": param - 1, "value": value})
	return err
}

func (f *FLStudio) ConfirmFXParam(track, fx, param int, timeout time.Duration) (float64, error) {
	if err := validateTrack(track); err != nil {
		return 0, err
	}
	if fx < 1 || param < 1 {
		return 0, ErrInvalidFX
	}
	at, err := f.slotOf(track, fx)
	if err != nil {
		return 0, err
	}
	reply, err := f.ask(timeout, map[string]any{"op": "fxget", "track": at.track(), "channel": at.index, "slot": at.slot, "param": param - 1})
	if err != nil {
		return 0, err
	}
	value, ok := numeric(reply["value"])
	if !ok || math.IsNaN(value) {
		return 0, fmt.Errorf("%w: unreadable reply", ErrValueUnknown)
	}
	return value, nil
}

func (f *FLStudio) ReadFXParam(track, fx, param int, timeout time.Duration) (float64, error) {
	return f.ConfirmFXParam(track, fx, param, timeout)
}

func (f *FLStudio) GetFXParam(track, fx, param int) (float64, error) {
	return f.ConfirmFXParam(track, fx, param, flReplyTimeout)
}
