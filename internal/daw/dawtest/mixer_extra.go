package dawtest

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/winterstim/tonelab/internal/daw"
)

var _ daw.MixerExtraClient = (*Fake)(nil)

func ensureTrackEQ(tr *Track) []EQBand {
	if len(tr.EQ) == 3 {
		return tr.EQ
	}
	return []EQBand{
		{Gain: 0.5, Frequency: 0.25, Bandwidth: 0.5},
		{Gain: 0.5, Frequency: 0.5, Bandwidth: 0.5},
		{Gain: 0.5, Frequency: 0.75, Bandwidth: 0.5},
	}
}

// MixerTrackInfo returns extended properties for one 1-based mixer track.
func (f *Fake) MixerTrackInfo(track int, timeout time.Duration) (daw.MixerTrackInfo, error) {
	if err := f.delay(timeout); err != nil {
		return daw.MixerTrackInfo{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	tr, err := f.track(track)
	if err != nil {
		return daw.MixerTrackInfo{}, err
	}
	color := tr.Color
	if color == "" {
		color = "#6E7880"
	}
	return daw.MixerTrackInfo{
		Number:           track,
		Name:             tr.Name,
		Color:            strings.ToUpper(color),
		Armed:            tr.Armed,
		StereoSep:        tr.StereoSep,
		PolarityReversed: tr.PolarityReversed,
		SwapChannels:     tr.SwapChannels,
		SlotsEnabled:     !tr.SlotsDisabled,
	}, nil
}

// SetTrackName renames one 1-based mixer track.
func (f *Fake) SetTrackName(track int, name string) error {
	return f.setTrackExtra(track, func(tr *Track) {
		if strings.TrimSpace(name) == "" {
			tr.Name = fmt.Sprintf("Insert %d", track)
			return
		}
		tr.Name = name
	})
}

// SetTrackColor sets one 1-based mixer track's #RRGGBB color.
func (f *Fake) SetTrackColor(track int, colorHex string) error {
	bgr, err := daw.ParseHexColor(colorHex)
	if err != nil {
		return err
	}
	normalized := daw.FormatHexColor(bgr)
	return f.setTrackExtra(track, func(tr *Track) { tr.Color = normalized })
}

// SetTrackArmed sets recording arm state on one mixer track.
func (f *Fake) SetTrackArmed(track int, armed bool) error {
	return f.setTrackExtra(track, func(tr *Track) { tr.Armed = armed })
}

// SetTrackStereoSep sets stereo separation (-1..1) on one mixer track.
func (f *Fake) SetTrackStereoSep(track int, sep float64) error {
	if math.IsNaN(sep) || math.IsInf(sep, 0) || sep < -1 || sep > 1 {
		return fmt.Errorf("%w: stereo separation must be between -1 and 1", daw.ErrValueOutOfRange)
	}
	return f.setTrackExtra(track, func(tr *Track) { tr.StereoSep = sep })
}

// SetTrackPolarity sets polarity inversion on one mixer track.
func (f *Fake) SetTrackPolarity(track int, reversed bool) error {
	return f.setTrackExtra(track, func(tr *Track) { tr.PolarityReversed = reversed })
}

// SetTrackSwapChannels swaps left/right channels on one mixer track.
func (f *Fake) SetTrackSwapChannels(track int, swap bool) error {
	return f.setTrackExtra(track, func(tr *Track) { tr.SwapChannels = swap })
}

// SetTrackSlotsEnabled enables or bypasses all FX slots on a mixer track.
func (f *Fake) SetTrackSlotsEnabled(track int, enabled bool) error {
	return f.setTrackExtra(track, func(tr *Track) { tr.SlotsDisabled = !enabled })
}

func (f *Fake) setTrackExtra(track int, apply func(*Track)) error {
	f.reply()
	f.mu.Lock()
	defer f.mu.Unlock()
	tr, err := f.track(track)
	if err != nil {
		return err
	}
	f.snapshot()
	apply(tr)
	return nil
}

// MixerEQ reads all 3 bands of the simulated track EQ.
func (f *Fake) MixerEQ(track int, timeout time.Duration) ([]daw.MixerEQBand, error) {
	if err := f.delay(timeout); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	tr, err := f.track(track)
	if err != nil {
		return nil, err
	}
	bands := ensureTrackEQ(tr)
	out := make([]daw.MixerEQBand, len(bands))
	for i, b := range bands {
		out[i] = daw.MixerEQBand{
			Band:        i + 1,
			Gain:        b.Gain,
			GainDB:      (b.Gain - 0.5) * 36.0,
			Frequency:   b.Frequency,
			FrequencyHz: 20.0 * math.Pow(1000.0, b.Frequency),
			Bandwidth:   b.Bandwidth,
		}
	}
	return out, nil
}

// SetMixerEQ sets normalized gain, frequency, and/or bandwidth (0..1) on band 1..3.
func (f *Fake) SetMixerEQ(track, band int, gain, freq, bandwidth *float64) error {
	if band < 1 || band > 3 {
		return fmt.Errorf("%w, got %d", daw.ErrInvalidEQBand, band)
	}
	if gain == nil && freq == nil && bandwidth == nil {
		return fmt.Errorf("%w: specify at least one of gain, frequency, or bandwidth", daw.ErrParamKind)
	}
	for _, ptr := range []*float64{gain, freq, bandwidth} {
		if ptr != nil {
			if err := valid(*ptr); err != nil {
				return err
			}
		}
	}
	f.reply()
	f.mu.Lock()
	defer f.mu.Unlock()
	tr, err := f.track(track)
	if err != nil {
		return err
	}
	f.snapshot()
	if len(tr.EQ) != 3 {
		tr.EQ = ensureTrackEQ(tr)
	}
	target := &tr.EQ[band-1]
	if gain != nil {
		target.Gain = *gain
	}
	if freq != nil {
		target.Frequency = *freq
	}
	if bandwidth != nil {
		target.Bandwidth = *bandwidth
	}
	return nil
}

// LinkTrackToChannel links a 1-based channel to a 1-based mixer track.
func (f *Fake) LinkTrackToChannel(track, channel int) error {
	if track < 1 {
		return daw.ErrInvalidTrack
	}
	if channel < 1 {
		return fmt.Errorf("%w, got %d", daw.ErrInvalidChannel, channel)
	}
	f.reply()
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, err := f.track(track); err != nil {
		return err
	}
	ch, err := f.channelPtr(channel)
	if err != nil {
		return err
	}
	f.snapshot()
	ch.TargetTrack = track
	for i := range f.session.Channels {
		f.session.Channels[i].Selected = i == channel-1
	}
	return nil
}

// SetMixerEQUnits inverts the fake's dB and Hz curves and sets normalized values.
func (f *Fake) SetMixerEQUnits(track, band int, gainDB, freqHz *float64) error {
	var gain, freq *float64
	if gainDB != nil {
		g := math.Min(1, math.Max(0, *gainDB/36.0+0.5))
		gain = &g
	}
	if freqHz != nil {
		fr := math.Min(1, math.Max(0, math.Log(*freqHz/20.0)/math.Log(1000.0)))
		freq = &fr
	}
	return f.SetMixerEQ(track, band, gain, freq, nil)
}
