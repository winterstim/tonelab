package daw

import (
	"fmt"
	"math"
	"time"
)

var _ ChannelClient = (*FLStudio)(nil)

func validateChannel(channel int) error {
	if channel < 1 {
		return fmt.Errorf("%w, got %d", ErrInvalidChannel, channel)
	}
	return nil
}

// Channels lists all channels in FL Studio's current channel rack view.
func (f *FLStudio) Channels(timeout time.Duration) ([]Channel, error) {
	reply, err := f.ask(timeout, map[string]any{"op": "chlist"})
	if err != nil {
		return nil, err
	}
	rawList, _ := reply["channels"].([]any)
	out := make([]Channel, 0, len(rawList))
	for _, item := range rawList {
		entry, _ := item.(map[string]any)
		out = append(out, decodeFLChannel(entry))
	}
	return out, nil
}

// Channel reads one 1-based channel's current state from FL Studio.
func (f *FLStudio) Channel(channel int, timeout time.Duration) (Channel, error) {
	if err := validateChannel(channel); err != nil {
		return Channel{}, err
	}
	reply, err := f.ask(timeout, map[string]any{"op": "chget", "channel": channel - 1})
	if err != nil {
		return Channel{}, err
	}
	return decodeFLChannel(reply), nil
}

// SetChannelName renames one 1-based channel in FL Studio.
func (f *FLStudio) SetChannelName(channel int, name string) error {
	return f.setChannelField(channel, "name", name, nil)
}

// SetChannelColor sets one 1-based channel's color from a #RRGGBB hex string.
func (f *FLStudio) SetChannelColor(channel int, colorHex string) error {
	bgr, err := ParseHexColor(colorHex)
	if err != nil {
		return err
	}
	return f.setChannelField(channel, "color", bgr, nil)
}

// SetChannelTargetTrack routes one 1-based channel to a mixer track (0 = Master).
func (f *FLStudio) SetChannelTargetTrack(channel, track int) error {
	if track < 0 {
		return fmt.Errorf("%w: target track %d must be >= 0", ErrInvalidTrack, track)
	}
	return f.setChannelField(channel, "target_track", track, nil)
}

// SetChannelVolume sets normalized volume (0.0 to 1.0) on one 1-based channel.
func (f *FLStudio) SetChannelVolume(channel int, value float64) error {
	if err := validateNormalized(value); err != nil {
		return err
	}
	return f.setChannelField(channel, "volume", value, nil)
}

// SetChannelVolumeDB sets channel volume in dB. Channel faders use a
// different curve from mixer faders, so the FL script searches FL's own
// dB reading rather than Tonelab converting with the mixer formula.
func (f *FLStudio) SetChannelVolumeDB(channel int, db float64) error {
	if _, err := VolumeFromDB(db); err != nil {
		return err
	}
	return f.setChannelField(channel, "volume_db", db, nil)
}

// SetChannelPan sets normalized pan (0.0 to 1.0, center 0.5) on one channel.
func (f *FLStudio) SetChannelPan(channel int, value float64) error {
	if err := validateNormalized(value); err != nil {
		return err
	}
	return f.setChannelField(channel, "pan", value*2-1, nil)
}

// SetChannelPitch sets channel pitch bend factor (-1..1) or cents offset.
func (f *FLStudio) SetChannelPitch(channel int, value float64, cents bool) error {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return ErrValueOutOfRange
	}
	mode := 0
	if cents {
		if value < -4800 || value > 4800 {
			return fmt.Errorf("%w: pitch cents must be between -4800 and 4800", ErrValueOutOfRange)
		}
		mode = 1
	} else if value < -1 || value > 1 {
		return fmt.Errorf("%w: normalized pitch must be between -1 and 1", ErrValueOutOfRange)
	}
	return f.setChannelField(channel, "pitch", value, map[string]any{"mode": mode})
}

// SetChannelMute sets channel mute state.
func (f *FLStudio) SetChannelMute(channel int, muted bool) error {
	return f.setChannelField(channel, "mute", muted, nil)
}

// SetChannelSolo sets channel solo state.
func (f *FLStudio) SetChannelSolo(channel int, soloed bool) error {
	return f.setChannelField(channel, "solo", soloed, nil)
}

// SetChannelSelected selects or deselects one channel, optionally exclusively.
func (f *FLStudio) SetChannelSelected(channel int, selected, exclusive bool) error {
	if exclusive {
		return f.setChannelField(channel, "selected", true, map[string]any{"exclusive": true})
	}
	return f.setChannelField(channel, "selected", selected, map[string]any{"exclusive": false})
}

// ChannelSteps reads steps 1..count of a channel in the active pattern.
func (f *FLStudio) ChannelSteps(channel, pattern, count int, timeout time.Duration) (StepGrid, error) {
	if err := validateChannel(channel); err != nil {
		return StepGrid{}, err
	}
	if pattern < 0 {
		return StepGrid{}, fmt.Errorf("%w: pattern must be >= 1", ErrValueOutOfRange)
	}
	if count < 1 || count > 64 {
		return StepGrid{}, fmt.Errorf("%w: step count must be between 1 and 64", ErrValueOutOfRange)
	}
	req := map[string]any{"op": "chstepsget", "channel": channel - 1, "steps": count}
	if pattern > 0 {
		req["pattern"] = pattern
	}
	reply, err := f.ask(timeout, req)
	if err != nil {
		return StepGrid{}, err
	}
	pat, _ := numeric(reply["pattern"])
	rawSteps, _ := reply["steps"].([]any)
	steps := make([]StepBit, 0, len(rawSteps))
	for _, raw := range rawSteps {
		item, _ := raw.(map[string]any)
		stepNum, _ := numeric(item["step"])
		on, _ := item["on"].(bool)
		steps = append(steps, StepBit{Step: int(stepNum), On: on})
	}
	return StepGrid{Channel: channel, Pattern: int(pat), Steps: steps}, nil
}

// SetChannelSteps writes a batch of step sequencer grid bits in one request.
func (f *FLStudio) SetChannelSteps(channel, pattern int, steps []StepBit) error {
	if err := validateChannel(channel); err != nil {
		return err
	}
	if pattern < 0 {
		return fmt.Errorf("%w: pattern must be >= 1", ErrValueOutOfRange)
	}
	if len(steps) == 0 || len(steps) > 128 {
		return fmt.Errorf("%w: provide 1 to 128 steps per batch", ErrValueOutOfRange)
	}
	encoded := make([]map[string]any, 0, len(steps))
	for _, step := range steps {
		if step.Step < 1 {
			return fmt.Errorf("%w, got %d", ErrInvalidStep, step.Step)
		}
		encoded = append(encoded, map[string]any{"step": step.Step, "on": step.On})
	}
	req := map[string]any{"op": "chstepsset", "channel": channel - 1, "steps": encoded}
	if pattern > 0 {
		req["pattern"] = pattern
	}
	_, err := f.ask(flReplyTimeout, req)
	return err
}

// QuickQuantizeChannel triggers FL Studio quick quantize on one channel.
func (f *FLStudio) QuickQuantizeChannel(channel int, startOnly bool) error {
	if err := validateChannel(channel); err != nil {
		return err
	}
	_, err := f.ask(flReplyTimeout, map[string]any{"op": "chquantize", "channel": channel - 1, "start_only": startOnly})
	return err
}

// ShowChannelEditor shows, hides, or toggles one channel's plugin/settings window.
func (f *FLStudio) ShowChannelEditor(channel int, visible *bool) error {
	if err := validateChannel(channel); err != nil {
		return err
	}
	req := map[string]any{"op": "cheditor", "channel": channel - 1}
	if visible != nil {
		req["visible"] = *visible
	}
	_, err := f.ask(flReplyTimeout, req)
	return err
}

func (f *FLStudio) setChannelField(channel int, param string, value any, extra map[string]any) error {
	if err := validateChannel(channel); err != nil {
		return err
	}
	req := map[string]any{"op": "chset", "channel": channel - 1, "param": param, "value": value}
	for k, v := range extra {
		req[k] = v
	}
	_, err := f.ask(flReplyTimeout, req)
	return err
}

func decodeFLChannel(entry map[string]any) Channel {
	num, _ := numeric(entry["n"])
	name, _ := entry["name"].(string)
	ctype, _ := numeric(entry["type"])
	typeName, _ := entry["type_name"].(string)
	target, _ := numeric(entry["target_track"])
	colorInt, _ := numeric(entry["color"])
	vol, _ := numeric(entry["volume"])
	volDB, _ := numeric(entry["volume_db"])
	rawPan, _ := numeric(entry["pan"])
	pitch, _ := numeric(entry["pitch"])
	cents, _ := numeric(entry["pitch_cents"])
	muted, _ := entry["muted"].(bool)
	soloed, _ := entry["soloed"].(bool)
	selected, _ := entry["selected"].(bool)
	return Channel{
		Number:      int(num),
		Name:        name,
		Type:        int(ctype),
		TypeName:    typeName,
		TargetTrack: int(target),
		Color:       FormatHexColor(int(colorInt)),
		Volume:      vol,
		VolumeDB:    volDB,
		Pan:         (rawPan + 1) / 2,
		Pitch:       pitch,
		PitchCents:  int(math.Round(cents)),
		Muted:       muted,
		Soloed:      soloed,
		Selected:    selected,
	}
}
