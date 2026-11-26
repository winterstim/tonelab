package daw

import (
	"fmt"
	"math"
	"time"
)

// Mixer fader calibration points, measured against FL's dB readout.
// https://github.com/olyrhc/flstudio-volume-converter
var faderCurve = [...]struct{ value, db float64 }{
	{0, -100},
	{.0002, -85},
	{.001, -70.5},
	{.0033, -60},
	{.0104, -50},
	{.03175, -40},
	{.092, -30},
	{.163, -24},
	{.232, -20},
	{.316, -16},
	{.418, -12},
	{.476, -10},
	{.536, -8},
	{.568, -7},
	{.6, -6},
	{.664, -4},
	{.732, -2},
	{.8, 0},
	{.87, 2},
	{.943, 4},
	{1, 5.6},
}

// VolumeFromDB converts decibels to FL Studio's normalized fader position.
func VolumeFromDB(db float64) (float64, error) {
	if math.IsNaN(db) || db < -100 || db > 5.6 {
		return 0, ErrValueOutOfRange
	}
	for i := 1; i < len(faderCurve); i++ {
		a, b := faderCurve[i-1], faderCurve[i]
		if db <= b.db {
			return a.value + (db-a.db)/(b.db-a.db)*(b.value-a.value), nil
		}
	}
	return 1, nil
}

// VolumeDB converts FL Studio's normalized fader position to decibels.
func VolumeDB(value float64) float64 {
	for i := 1; i < len(faderCurve); i++ {
		a, b := faderCurve[i-1], faderCurve[i]
		if value <= b.value {
			return a.db + (value-a.value)/(b.value-a.value)*(b.db-a.db)
		}
	}
	return 5.6
}

// ReadVolumeDB reads volume in decibels using the DAW display when available.
func (f *FLStudio) ReadVolumeDB(track int, timeout time.Duration) (float64, error) {
	if err := validateTrack(track); err != nil {
		return 0, err
	}
	reply, err := f.ask(timeout, map[string]any{"op": "get", "track": track, "name": "volume_db"})
	if err != nil {
		return 0, err
	}
	db, ok := reply["value"].(float64)
	if !ok {
		return 0, ErrValueUnknown
	}
	return db, nil
}

// SetVolumeDB measures the native fader response so conversion is independent
// of the approximate lookup table and FL's rounding of fader positions.
// It returns the last written position even if the target was not confirmed.
func SetVolumeDB(client Client, track int, target float64) (value float64, wrote bool, err error) {
	value, err = VolumeFromDB(target)
	if err != nil {
		return value, false, err
	}
	source, ok := client.(interface {
		ReadVolumeDB(int, time.Duration) (float64, error)
	})
	if !ok {
		err = client.SetTrackVolume(track, value)
		return value, err == nil, err
	}
	low, high := 0.0, 1.0
	next := value
	for i := 0; i < 18; i++ {
		if err = client.SetTrackVolume(track, next); err != nil {
			return value, wrote, err
		}
		value, wrote = next, true
		var actual float64
		actual, err = source.ReadVolumeDB(track, flReplyTimeout)
		if err != nil {
			return value, true, err
		}
		if math.Abs(actual-target) <= .01 {
			return value, true, nil
		}
		if actual < target {
			low = value
		} else {
			high = value
		}
		next = nextFaderPosition(low, high, target, actual, i == 0)
	}
	return value, wrote, fmt.Errorf("FL did not reach %.2f dB within 0.01 dB", target)
}

func nextFaderPosition(low, high, target, actual float64, applyCorrection bool) float64 {
	if applyCorrection {
		if correction, err := VolumeFromDB(target + (target - actual)); err == nil && correction > low && correction < high {
			return correction
		}
	}
	return (low + high) / 2
}
