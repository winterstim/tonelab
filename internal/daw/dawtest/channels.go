package dawtest

import (
	"fmt"
	"maps"
	"math"
	"strings"
	"time"

	"github.com/winterstim/tonelab/internal/daw"
)

var _ daw.ChannelClient = (*Fake)(nil)

func (f *Fake) channelPtr(channel int) (*Channel, error) {
	if channel < 1 {
		return nil, fmt.Errorf("%w, got %d", daw.ErrInvalidChannel, channel)
	}
	if channel > len(f.session.Channels) {
		return nil, daw.ErrValueUnknown
	}
	return &f.session.Channels[channel-1], nil
}

func (f *Fake) currentPattern() int {
	if f.activePattern < 1 {
		return 1
	}
	return f.activePattern
}

func (f *Fake) totalPatterns() int {
	return max(1, max(f.patternCount, len(f.session.Patterns)))
}

func (f *Fake) channelSnapshot(index int, ch Channel) daw.Channel {
	color := ch.Color
	if color == "" {
		color = "#6E7880"
	}
	typeName := ch.TypeName
	if typeName == "" {
		typeName = channelTypeName(ch.Type)
	}
	return daw.Channel{
		Number:      index + 1,
		Name:        ch.Name,
		Type:        ch.Type,
		TypeName:    typeName,
		TargetTrack: ch.TargetTrack,
		Color:       strings.ToUpper(color),
		Volume:      ch.Volume,
		VolumeDB:    daw.VolumeDB(ch.Volume),
		Pan:         (ch.Pan + 1) / 2,
		Pitch:       ch.Pitch,
		PitchCents:  ch.PitchCents,
		Muted:       ch.Muted,
		Soloed:      ch.Soloed,
		Selected:    ch.Selected,
	}
}

func channelTypeName(kind int) string {
	switch kind {
	case 0:
		return "sampler"
	case 1:
		return "hybrid"
	case 2:
		return "generator"
	case 3:
		return "layer"
	case 4:
		return "audio_clip"
	case 5:
		return "auto_clip"
	default:
		return "unknown"
	}
}

// Channels lists all channels in the simulated channel rack.
func (f *Fake) Channels(timeout time.Duration) ([]daw.Channel, error) {
	if err := f.delay(timeout); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]daw.Channel, len(f.session.Channels))
	for i, ch := range f.session.Channels {
		out[i] = f.channelSnapshot(i, ch)
	}
	return out, nil
}

// Channel returns the state of one 1-based channel.
func (f *Fake) Channel(channel int, timeout time.Duration) (daw.Channel, error) {
	if err := f.delay(timeout); err != nil {
		return daw.Channel{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	ch, err := f.channelPtr(channel)
	if err != nil {
		return daw.Channel{}, err
	}
	return f.channelSnapshot(channel-1, *ch), nil
}

// SetChannelName renames one 1-based channel.
func (f *Fake) SetChannelName(channel int, name string) error {
	f.reply()
	f.mu.Lock()
	defer f.mu.Unlock()
	ch, err := f.channelPtr(channel)
	if err != nil {
		return err
	}
	f.snapshot()
	ch.Name = name
	return nil
}

// SetChannelColor sets one 1-based channel's #RRGGBB hex color.
func (f *Fake) SetChannelColor(channel int, colorHex string) error {
	bgr, err := daw.ParseHexColor(colorHex)
	if err != nil {
		return err
	}
	normalized := daw.FormatHexColor(bgr)
	f.reply()
	f.mu.Lock()
	defer f.mu.Unlock()
	ch, err := f.channelPtr(channel)
	if err != nil {
		return err
	}
	f.snapshot()
	ch.Color = normalized
	return nil
}

// SetChannelTargetTrack routes one channel to mixer track (0 = Master).
func (f *Fake) SetChannelTargetTrack(channel, track int) error {
	if track < 0 {
		return fmt.Errorf("%w: target track %d must be >= 0", daw.ErrInvalidTrack, track)
	}
	f.reply()
	f.mu.Lock()
	defer f.mu.Unlock()
	if track > len(f.session.Tracks) {
		return daw.ErrValueUnknown
	}
	ch, err := f.channelPtr(channel)
	if err != nil {
		return err
	}
	f.snapshot()
	ch.TargetTrack = track
	return nil
}

// SetChannelVolume sets normalized channel volume (0..1).
func (f *Fake) SetChannelVolume(channel int, value float64) error {
	if err := valid(value); err != nil {
		return err
	}
	f.reply()
	f.mu.Lock()
	defer f.mu.Unlock()
	ch, err := f.channelPtr(channel)
	if err != nil {
		return err
	}
	f.snapshot()
	ch.Volume = value
	return nil
}

// SetChannelVolumeDB sets channel volume in dB using the mixer curve.
func (f *Fake) SetChannelVolumeDB(channel int, db float64) error {
	value, err := daw.VolumeFromDB(db)
	if err != nil {
		return err
	}
	return f.SetChannelVolume(channel, value)
}

// SetChannelPan sets normalized channel pan (0..1, center 0.5).
func (f *Fake) SetChannelPan(channel int, value float64) error {
	if err := valid(value); err != nil {
		return err
	}
	f.reply()
	f.mu.Lock()
	defer f.mu.Unlock()
	ch, err := f.channelPtr(channel)
	if err != nil {
		return err
	}
	f.snapshot()
	ch.Pan = value*2 - 1
	return nil
}

// SetChannelPitch sets channel pitch bend (-1..1) or cents (-4800..4800).
func (f *Fake) SetChannelPitch(channel int, value float64, cents bool) error {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return daw.ErrValueOutOfRange
	}
	if cents {
		if value < -4800 || value > 4800 {
			return fmt.Errorf("%w: pitch cents must be between -4800 and 4800", daw.ErrValueOutOfRange)
		}
	} else if value < -1 || value > 1 {
		return fmt.Errorf("%w: normalized pitch must be between -1 and 1", daw.ErrValueOutOfRange)
	}
	f.reply()
	f.mu.Lock()
	defer f.mu.Unlock()
	ch, err := f.channelPtr(channel)
	if err != nil {
		return err
	}
	f.snapshot()
	if cents {
		ch.PitchCents = int(math.Round(value))
		ch.Pitch = math.Max(-1, math.Min(1, value/200.0))
	} else {
		ch.Pitch = value
		ch.PitchCents = int(math.Round(value * 200))
	}
	return nil
}

// SetChannelMute sets channel mute state.
func (f *Fake) SetChannelMute(channel int, muted bool) error {
	f.reply()
	f.mu.Lock()
	defer f.mu.Unlock()
	ch, err := f.channelPtr(channel)
	if err != nil {
		return err
	}
	f.snapshot()
	ch.Muted = muted
	return nil
}

// SetChannelSolo sets channel solo state.
func (f *Fake) SetChannelSolo(channel int, soloed bool) error {
	f.reply()
	f.mu.Lock()
	defer f.mu.Unlock()
	ch, err := f.channelPtr(channel)
	if err != nil {
		return err
	}
	f.snapshot()
	ch.Soloed = soloed
	return nil
}

// SetChannelSelected selects or deselects one channel, optionally exclusively.
func (f *Fake) SetChannelSelected(channel int, selected, exclusive bool) error {
	f.reply()
	f.mu.Lock()
	defer f.mu.Unlock()
	ch, err := f.channelPtr(channel)
	if err != nil {
		return err
	}
	f.snapshot()
	if exclusive {
		for i := range f.session.Channels {
			f.session.Channels[i].Selected = i == channel-1
		}
		return nil
	}
	ch.Selected = selected
	return nil
}

// ChannelSteps reads steps 1..count for one channel on the active pattern.
func (f *Fake) ChannelSteps(channel, pattern, count int, timeout time.Duration) (daw.StepGrid, error) {
	if pattern < 0 {
		return daw.StepGrid{}, fmt.Errorf("%w: pattern must be >= 1", daw.ErrValueOutOfRange)
	}
	if count < 1 || count > 64 {
		return daw.StepGrid{}, fmt.Errorf("%w: step count must be between 1 and 64", daw.ErrValueOutOfRange)
	}
	if err := f.delay(timeout); err != nil {
		return daw.StepGrid{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	ch, err := f.channelPtr(channel)
	if err != nil {
		return daw.StepGrid{}, err
	}
	active := f.currentPattern()
	if pattern > 0 && pattern != active {
		return daw.StepGrid{}, fmt.Errorf("%w: switch to pattern %d first to read its steps", daw.ErrValueUnknown, pattern)
	}
	grid := ch.Steps[active]
	steps := make([]daw.StepBit, 0, count)
	for i := 1; i <= count; i++ {
		steps = append(steps, daw.StepBit{Step: i, On: grid[i]})
	}
	return daw.StepGrid{Channel: channel, Pattern: active, Steps: steps}, nil
}

// SetChannelSteps applies a batch of step sequencer updates on one channel.
func (f *Fake) SetChannelSteps(channel, pattern int, steps []daw.StepBit) error {
	if pattern < 0 {
		return fmt.Errorf("%w: pattern must be >= 1", daw.ErrValueOutOfRange)
	}
	if len(steps) == 0 || len(steps) > 128 {
		return fmt.Errorf("%w: provide 1 to 128 steps per batch", daw.ErrValueOutOfRange)
	}
	for _, s := range steps {
		if s.Step < 1 {
			return fmt.Errorf("%w, got %d", daw.ErrInvalidStep, s.Step)
		}
	}
	f.reply()
	f.mu.Lock()
	defer f.mu.Unlock()
	ch, err := f.channelPtr(channel)
	if err != nil {
		return err
	}
	pat := f.currentPattern()
	if pattern > 0 {
		if pattern > f.totalPatterns() {
			return daw.ErrValueUnknown
		}
		pat = pattern
	}
	f.snapshot()
	if pattern > 0 {
		f.activePattern = pat
	}
	if ch.Steps == nil {
		ch.Steps = map[int]map[int]bool{}
	}
	grid := maps.Clone(ch.Steps[pat])
	if grid == nil {
		grid = map[int]bool{}
	}
	for _, s := range steps {
		grid[s.Step] = s.On
	}
	ch.Steps[pat] = grid
	return nil
}

// QuickQuantizeChannel records a quantize request on one channel (not undoable).
func (f *Fake) QuickQuantizeChannel(channel int, _ bool) error {
	f.reply()
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, err := f.channelPtr(channel); err != nil {
		return err
	}
	return nil
}

// ShowChannelEditor sets or toggles one channel's editor window visibility (not undoable).
func (f *Fake) ShowChannelEditor(channel int, visible *bool) error {
	f.reply()
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, err := f.channelPtr(channel); err != nil {
		return err
	}
	if f.channelEditors == nil {
		f.channelEditors = map[int]bool{}
	}
	if visible == nil {
		f.channelEditors[channel] = !f.channelEditors[channel]
	} else {
		f.channelEditors[channel] = *visible
	}
	return nil
}
