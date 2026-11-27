package agent

import (
	"strings"

	"github.com/winterstim/tonelab/internal/daw"
)

type channelPropSpec struct {
	apply    func(daw.ChannelClient) error
	matches  func(daw.Channel) bool
	oldValue func(daw.Channel) any
	restore  func(daw.ChannelClient, daw.Channel, []daw.Channel) bool
}

func prepareChannelProp(v channelWriteArgs) (channelPropSpec, *Result) {
	switch v.Action {
	case "name", "color", "target_track":
		return prepareChannelIdentityProp(v)
	case "volume", "pan", "pitch":
		return prepareChannelLevelProp(v)
	case "mute", "solo", "select":
		return prepareChannelSwitchProp(v)
	default:
		res := invalidArguments("Unsupported channel action.")
		return channelPropSpec{}, &res
	}
}

func prepareChannelIdentityProp(v channelWriteArgs) (channelPropSpec, *Result) {
	switch v.Action {
	case "name":
		if v.Name == nil {
			res := invalidArguments("name is required.")
			return channelPropSpec{}, &res
		}
		name := *v.Name
		return channelPropSpec{
			apply:    func(c daw.ChannelClient) error { return c.SetChannelName(v.Channel, name) },
			matches:  func(ch daw.Channel) bool { return ch.Name == name },
			oldValue: func(ch daw.Channel) any { return ch.Name },
			restore: func(c daw.ChannelClient, old daw.Channel, _ []daw.Channel) bool {
				return c.SetChannelName(v.Channel, old.Name) == nil
			},
		}, nil
	case "color":
		hex, errRes := normalizeHexColorArg(v.Color)
		if errRes != nil {
			return channelPropSpec{}, errRes
		}
		return channelPropSpec{
			apply:    func(c daw.ChannelClient) error { return c.SetChannelColor(v.Channel, hex) },
			matches:  func(ch daw.Channel) bool { return strings.EqualFold(ch.Color, hex) },
			oldValue: func(ch daw.Channel) any { return ch.Color },
			restore: func(c daw.ChannelClient, old daw.Channel, _ []daw.Channel) bool {
				return c.SetChannelColor(v.Channel, old.Color) == nil
			},
		}, nil
	default:
		if v.Track == nil || *v.Track < 0 {
			res := invalidArguments("track_id >= 0 is required.")
			return channelPropSpec{}, &res
		}
		track := *v.Track
		return channelPropSpec{
			apply:    func(c daw.ChannelClient) error { return c.SetChannelTargetTrack(v.Channel, track) },
			matches:  func(ch daw.Channel) bool { return ch.TargetTrack == track },
			oldValue: func(ch daw.Channel) any { return ch.TargetTrack },
			restore: func(c daw.ChannelClient, old daw.Channel, _ []daw.Channel) bool {
				return c.SetChannelTargetTrack(v.Channel, old.TargetTrack) == nil
			},
		}, nil
	}
}

func prepareChannelLevelProp(v channelWriteArgs) (channelPropSpec, *Result) {
	switch v.Action {
	case "volume":
		norm, errRes := resolveChannelVolume(v)
		if errRes != nil {
			return channelPropSpec{}, errRes
		}
		if v.DB != nil {
			db := *v.DB
			return channelPropSpec{
				apply:    func(c daw.ChannelClient) error { return c.SetChannelVolumeDB(v.Channel, db) },
				matches:  func(ch daw.Channel) bool { return absDiff(ch.VolumeDB, db) <= 0.1 },
				oldValue: func(ch daw.Channel) any { return ch.Volume },
				restore: func(c daw.ChannelClient, old daw.Channel, _ []daw.Channel) bool {
					return c.SetChannelVolume(v.Channel, old.Volume) == nil
				},
			}, nil
		}
		return channelPropSpec{
			apply:    func(c daw.ChannelClient) error { return c.SetChannelVolume(v.Channel, norm) },
			matches:  func(ch daw.Channel) bool { return absDiff(ch.Volume, norm) <= 0.01 },
			oldValue: func(ch daw.Channel) any { return ch.Volume },
			restore: func(c daw.ChannelClient, old daw.Channel, _ []daw.Channel) bool {
				return c.SetChannelVolume(v.Channel, old.Volume) == nil
			},
		}, nil
	case "pan":
		norm, errRes := resolveChannelPan(v)
		if errRes != nil {
			return channelPropSpec{}, errRes
		}
		return channelPropSpec{
			apply:    func(c daw.ChannelClient) error { return c.SetChannelPan(v.Channel, norm) },
			matches:  func(ch daw.Channel) bool { return absDiff(ch.Pan, norm) <= 0.01 },
			oldValue: func(ch daw.Channel) any { return ch.Pan },
			restore: func(c daw.ChannelClient, old daw.Channel, _ []daw.Channel) bool {
				return c.SetChannelPan(v.Channel, old.Pan) == nil
			},
		}, nil
	default:
		return prepareChannelPitchProp(v)
	}
}

func prepareChannelPitchProp(v channelWriteArgs) (channelPropSpec, *Result) {
	if (v.Value == nil && v.Cents == nil) || (v.Value != nil && v.Cents != nil) {
		res := invalidArguments("Specify either value (-1..1) or cents (-4800..4800).")
		return channelPropSpec{}, &res
	}
	isCents := v.Cents != nil
	val := 0.0
	if isCents {
		val = *v.Cents
		if val < -4800 || val > 4800 {
			res := invalidArguments("cents must be between -4800 and 4800.")
			return channelPropSpec{}, &res
		}
	} else {
		val = *v.Value
		if val < -1 || val > 1 {
			res := invalidArguments("pitch value must be between -1 and 1.")
			return channelPropSpec{}, &res
		}
	}
	return channelPropSpec{
		apply: func(c daw.ChannelClient) error { return c.SetChannelPitch(v.Channel, val, isCents) },
		matches: func(ch daw.Channel) bool {
			if isCents {
				return absDiff(float64(ch.PitchCents), val) <= 2
			}
			return absDiff(ch.Pitch, val) <= 0.02
		},
		oldValue: func(ch daw.Channel) any { return ch.Pitch },
		restore: func(c daw.ChannelClient, old daw.Channel, _ []daw.Channel) bool {
			return c.SetChannelPitch(v.Channel, old.Pitch, false) == nil
		},
	}, nil
}

func prepareChannelSwitchProp(v channelWriteArgs) (channelPropSpec, *Result) {
	if v.Action == "select" {
		return prepareChannelSelectProp(v)
	}
	if v.Enabled == nil {
		res := invalidArguments("enabled boolean is required.")
		return channelPropSpec{}, &res
	}
	enabled := *v.Enabled
	if v.Action == "mute" {
		return channelPropSpec{
			apply:    func(c daw.ChannelClient) error { return c.SetChannelMute(v.Channel, enabled) },
			matches:  func(ch daw.Channel) bool { return ch.Muted == enabled },
			oldValue: func(ch daw.Channel) any { return ch.Muted },
			restore: func(c daw.ChannelClient, old daw.Channel, _ []daw.Channel) bool {
				return c.SetChannelMute(v.Channel, old.Muted) == nil
			},
		}, nil
	}
	return channelPropSpec{
		apply:    func(c daw.ChannelClient) error { return c.SetChannelSolo(v.Channel, enabled) },
		matches:  func(ch daw.Channel) bool { return ch.Soloed == enabled },
		oldValue: func(ch daw.Channel) any { return ch.Soloed },
		restore: func(c daw.ChannelClient, old daw.Channel, _ []daw.Channel) bool {
			return c.SetChannelSolo(v.Channel, old.Soloed) == nil
		},
	}, nil
}

func prepareChannelSelectProp(v channelWriteArgs) (channelPropSpec, *Result) {
	if !v.Exclusive && v.Enabled == nil {
		res := invalidArguments("enabled boolean or exclusive=true is required.")
		return channelPropSpec{}, &res
	}
	enabled := v.Exclusive
	if v.Enabled != nil {
		enabled = *v.Enabled
	}
	excl := v.Exclusive
	return channelPropSpec{
		apply:    func(c daw.ChannelClient) error { return c.SetChannelSelected(v.Channel, enabled, excl) },
		matches:  func(ch daw.Channel) bool { return ch.Selected == (enabled || excl) },
		oldValue: func(ch daw.Channel) any { return ch.Selected },
		restore: func(c daw.ChannelClient, old daw.Channel, all []daw.Channel) bool {
			if excl && len(all) > 0 {
				return restoreSelectedChannels(c, all)
			}
			return c.SetChannelSelected(v.Channel, old.Selected, false) == nil
		},
	}, nil
}

func restoreSelectedChannels(c daw.ChannelClient, all []daw.Channel) bool {
	for _, prev := range all {
		if err := c.SetChannelSelected(prev.Number, prev.Selected, false); err != nil {
			return false
		}
	}
	return true
}

func resolveChannelVolume(v channelWriteArgs) (float64, *Result) {
	if (v.Value == nil && v.DB == nil) || (v.Value != nil && v.DB != nil) {
		res := invalidArguments("Specify either value (0..1) or db (-100..5.6).")
		return 0, &res
	}
	if v.DB != nil {
		n, err := daw.VolumeFromDB(*v.DB)
		if err != nil {
			res := invalidArguments("db must be between -100 and 5.6.")
			return 0, &res
		}
		return n, nil
	}
	if *v.Value < 0 || *v.Value > 1 {
		res := invalidArguments("volume value must be between 0 and 1.")
		return 0, &res
	}
	return *v.Value, nil
}

func resolveChannelPan(v channelWriteArgs) (float64, *Result) {
	if (v.Value == nil && v.Percent == nil) || (v.Value != nil && v.Percent != nil) {
		res := invalidArguments("Specify either value (0..1) or percent (-100..100).")
		return 0, &res
	}
	if v.Percent != nil {
		if *v.Percent < -100 || *v.Percent > 100 {
			res := invalidArguments("percent must be between -100 and 100.")
			return 0, &res
		}
		return (*v.Percent + 100) / 200, nil
	}
	if *v.Value < 0 || *v.Value > 1 {
		res := invalidArguments("pan value must be between 0 and 1.")
		return 0, &res
	}
	return *v.Value, nil
}

func absDiff(a, b float64) float64 {
	if a > b {
		return a - b
	}
	return b - a
}
