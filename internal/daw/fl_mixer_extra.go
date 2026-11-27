package daw

import (
	"fmt"
	"math"
	"time"
)

var _ MixerExtraClient = (*FLStudio)(nil)

// MixerTrackInfo reads extended mixer track properties from FL Studio.
func (f *FLStudio) MixerTrackInfo(track int, timeout time.Duration) (MixerTrackInfo, error) {
	if err := validateTrack(track); err != nil {
		return MixerTrackInfo{}, err
	}
	reply, err := f.ask(timeout, map[string]any{"op": "mixinfo", "track": track})
	if err != nil {
		return MixerTrackInfo{}, err
	}
	return decodeFLMixerTrackInfo(track, reply), nil
}

// SetTrackName sets a 1-based mixer track's name.
func (f *FLStudio) SetTrackName(track int, name string) error {
	return f.setMixerExtra(track, "name", name)
}

// SetTrackColor sets a 1-based mixer track's #RRGGBB color.
func (f *FLStudio) SetTrackColor(track int, colorHex string) error {
	bgr, err := ParseHexColor(colorHex)
	if err != nil {
		return err
	}
	return f.setMixerExtra(track, "color", bgr)
}

// SetTrackArmed sets a 1-based mixer track's recording arm state.
func (f *FLStudio) SetTrackArmed(track int, armed bool) error {
	return f.setMixerExtra(track, "armed", armed)
}

// SetTrackStereoSep sets stereo separation (-1.0 to 1.0) on one mixer track.
func (f *FLStudio) SetTrackStereoSep(track int, sep float64) error {
	if math.IsNaN(sep) || math.IsInf(sep, 0) || sep < -1 || sep > 1 {
		return fmt.Errorf("%w: stereo separation must be between -1 and 1", ErrValueOutOfRange)
	}
	return f.setMixerExtra(track, "stereo_sep", sep)
}

// SetTrackPolarity sets polarity inversion on one mixer track.
func (f *FLStudio) SetTrackPolarity(track int, reversed bool) error {
	return f.setMixerExtra(track, "polarity", reversed)
}

// SetTrackSwapChannels swaps L/R stereo channels on one mixer track.
func (f *FLStudio) SetTrackSwapChannels(track int, swap bool) error {
	return f.setMixerExtra(track, "swap_channels", swap)
}

// SetTrackSlotsEnabled enables or bypasses all effect slots on a mixer track.
func (f *FLStudio) SetTrackSlotsEnabled(track int, enabled bool) error {
	return f.setMixerExtra(track, "slots_enabled", enabled)
}

// MixerEQ reads all bands of FL Studio's built-in 3-band mixer EQ.
func (f *FLStudio) MixerEQ(track int, timeout time.Duration) ([]MixerEQBand, error) {
	if err := validateTrack(track); err != nil {
		return nil, err
	}
	reply, err := f.ask(timeout, map[string]any{"op": "mixeq_get", "track": track})
	if err != nil {
		return nil, err
	}
	rawBands, _ := reply["bands"].([]any)
	out := make([]MixerEQBand, 0, len(rawBands))
	for _, raw := range rawBands {
		entry, _ := raw.(map[string]any)
		band, _ := numeric(entry["band"])
		gain, _ := numeric(entry["gain"])
		gainDB, _ := numeric(entry["gain_db"])
		freq, _ := numeric(entry["frequency"])
		freqHz, _ := numeric(entry["frequency_hz"])
		bw, _ := numeric(entry["bandwidth"])
		out = append(out, MixerEQBand{
			Band:        int(band),
			Gain:        gain,
			GainDB:      gainDB,
			Frequency:   freq,
			FrequencyHz: freqHz,
			Bandwidth:   bw,
		})
	}
	return out, nil
}

// SetMixerEQ sets normalized gain, frequency, and/or bandwidth (0..1) on 1-based band 1..3.
func (f *FLStudio) SetMixerEQ(track, band int, gain, freq, bandwidth *float64) error {
	if err := validateTrack(track); err != nil {
		return err
	}
	if band < 1 || band > 3 {
		return fmt.Errorf("%w, got %d", ErrInvalidEQBand, band)
	}
	if gain == nil && freq == nil && bandwidth == nil {
		return fmt.Errorf("%w: specify at least one of gain, frequency, or bandwidth", ErrParamKind)
	}
	req := map[string]any{"op": "mixeq_set", "track": track, "band": band - 1}
	for name, ptr := range map[string]*float64{"gain": gain, "frequency": freq, "bandwidth": bandwidth} {
		if ptr != nil {
			if err := validateNormalized(*ptr); err != nil {
				return err
			}
			req[name] = *ptr
		}
	}
	_, err := f.ask(flReplyTimeout, req)
	return err
}

// SetMixerEQUnits sets band gain in dB and/or frequency in Hz. FL exposes
// only normalized setters, so the script searches FL's own unit readings.
func (f *FLStudio) SetMixerEQUnits(track, band int, gainDB, freqHz *float64) error {
	if err := validateTrack(track); err != nil {
		return err
	}
	if band < 1 || band > 3 {
		return fmt.Errorf("%w, got %d", ErrInvalidEQBand, band)
	}
	if gainDB == nil && freqHz == nil {
		return fmt.Errorf("%w: specify gain_db or frequency_hz", ErrParamKind)
	}
	req := map[string]any{"op": "mixeq_set", "track": track, "band": band - 1}
	if gainDB != nil {
		req["gain_db"] = *gainDB
	}
	if freqHz != nil {
		req["frequency_hz"] = *freqHz
	}
	_, err := f.ask(flReplyTimeout, req)
	return err
}

// LinkTrackToChannel links a 1-based channel rack slot to a 1-based mixer track.
func (f *FLStudio) LinkTrackToChannel(track, channel int) error {
	if err := validateTrack(track); err != nil {
		return err
	}
	if err := validateChannel(channel); err != nil {
		return err
	}
	_, err := f.ask(flReplyTimeout, map[string]any{"op": "mixlink", "track": track, "channel": channel - 1})
	return err
}

func (f *FLStudio) setMixerExtra(track int, param string, value any) error {
	if err := validateTrack(track); err != nil {
		return err
	}
	_, err := f.ask(flReplyTimeout, map[string]any{"op": "mixset_extra", "track": track, "param": param, "value": value})
	return err
}

func decodeFLMixerTrackInfo(track int, entry map[string]any) MixerTrackInfo {
	name, _ := entry["name"].(string)
	colorInt, _ := numeric(entry["color"])
	armed, _ := entry["armed"].(bool)
	sep, _ := numeric(entry["stereo_sep"])
	polarity, _ := entry["polarity_reversed"].(bool)
	swap, _ := entry["swap_channels"].(bool)
	slots, _ := entry["slots_enabled"].(bool)
	return MixerTrackInfo{
		Number:           track,
		Name:             name,
		Color:            FormatHexColor(int(colorInt)),
		Armed:            armed,
		StereoSep:        sep,
		PolarityReversed: polarity,
		SwapChannels:     swap,
		SlotsEnabled:     slots,
	}
}
