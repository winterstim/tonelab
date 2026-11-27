package daw

import (
	"time"
)

// ReadTrackSendVolume queries the destination-indexed mixer route directly.
func (f *FLStudio) ReadTrackSendVolume(track, destination int, timeout time.Duration) (float64, error) {
	state, err := f.ReadSendState(track, destination, timeout)
	return state.Value, err
}

func (f *FLStudio) RemoveSend(track, destination int) error {
	if err := validateTrack(track); err != nil {
		return err
	}
	if destination < 1 {
		return ErrInvalidSend
	}
	_, err := f.ask(flReplyTimeout, map[string]any{"op": "routeremove", "track": track, "to": destination})
	return err
}

func (f *FLStudio) ReadSendState(track, destination int, timeout time.Duration) (SendState, error) {
	if err := validateTrack(track); err != nil {
		return SendState{}, err
	}
	if destination < 1 {
		return SendState{}, ErrInvalidSend
	}
	reply, err := f.ask(timeout, map[string]any{"op": "routeget", "track": track, "to": destination})
	if err != nil {
		return SendState{}, err
	}
	value, ok := reply["value"].(float64)
	if !ok {
		return SendState{}, ErrValueUnknown
	}
	routed, ok := reply["routed"].(bool)
	if !ok {
		return SendState{}, ErrValueUnknown
	}
	return SendState{Routed: routed, Value: value}, nil
}

func (f *FLStudio) VersionInfo(timeout time.Duration) (VersionInfo, error) {
	reply, err := f.ask(timeout, map[string]any{"op": "ping"})
	if err != nil {
		return VersionInfo{}, err
	}
	version, _ := reply["fl_version"].(string)
	api, _ := numeric(reply["scripting_api"])
	return VersionInfo{FLVersion: version, ScriptingAPI: int(api)}, nil
}

func (f *FLStudio) TransportState(timeout time.Duration) (TransportState, error) {
	reply, err := f.ask(timeout, map[string]any{"op": "transport_state"})
	if err != nil {
		return TransportState{}, err
	}
	playing, ok := reply["playing"].(bool)
	position, hasPosition := numeric(reply["position"])
	if !ok || !hasPosition {
		return TransportState{}, ErrValueUnknown
	}
	loopMode, _ := reply["loop_mode"].(string)
	recording, _ := reply["recording"].(bool)
	tempoBPM, _ := numeric(reply["tempo_bpm"])
	metronome, _ := reply["metronome"].(bool)
	precount, _ := reply["precount"].(bool)
	ticks, _ := numeric(reply["position_ticks"])
	ppq, _ := numeric(reply["ppq"])
	return TransportState{
		PositionTicks: int(ticks),
		PPQ:           int(ppq),
		Bar:           BarFromTicks(int(ticks), int(ppq)),
		Playing:       playing,
		Position:      position,
		LoopMode:      loopMode,
		Recording:     recording,
		TempoBPM:      tempoBPM,
		Metronome:     metronome,
		Precount:      precount,
	}, nil
}
