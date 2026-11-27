package dawtest

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/winterstim/tonelab/internal/daw"
)

// Session describes mixer and plugin state for an in-memory DAW fixture.
type Session struct {
	Tracks         []Track         `json:"tracks"`
	Channels       []Channel       `json:"channels,omitempty"`
	Patterns       []Pattern       `json:"patterns,omitempty"`
	PlaylistTracks []PlaylistTrack `json:"playlist_tracks,omitempty"`
	Markers        []string        `json:"markers,omitempty"`
	Position       float64         `json:"position,omitempty"`
	PositionTicks  int             `json:"position_ticks,omitempty"`
	LoopMode       string          `json:"loop_mode,omitempty"`
	TempoBPM       float64         `json:"tempo_bpm,omitempty"`
	Recording      bool            `json:"recording,omitempty"`
	Metronome      bool            `json:"metronome,omitempty"`
	Precount       bool            `json:"precount,omitempty"`
	Playing        bool            `json:"playing,omitempty"`
	Unconfirmed    bool            `json:"unconfirmed,omitempty"`
}

// PlaylistTrack stores playlist track header state for a fixture track.
type PlaylistTrack struct {
	Name     string `json:"name"`
	Color    string `json:"color,omitempty"`
	Muted    bool   `json:"muted,omitempty"`
	Soloed   bool   `json:"soloed,omitempty"`
	Selected bool   `json:"selected,omitempty"`
}

// Pattern stores pattern metadata for a fixture pattern.
type Pattern struct {
	Name     string `json:"name"`
	Length   int    `json:"length_beats,omitempty"`
	Color    string `json:"color,omitempty"`
	Selected bool   `json:"selected,omitempty"`
}

// Channel stores channel rack state for a fixture channel.
type Channel struct {
	Name        string               `json:"name"`
	Type        int                  `json:"type"`
	TypeName    string               `json:"type_name,omitempty"`
	TargetTrack int                  `json:"target_track"`
	Color       string               `json:"color,omitempty"`
	Volume      float64              `json:"volume"`
	Pan         float64              `json:"pan"`
	Pitch       float64              `json:"pitch"`
	PitchCents  int                  `json:"pitch_cents,omitempty"`
	Muted       bool                 `json:"muted,omitempty"`
	Soloed      bool                 `json:"soloed,omitempty"`
	Selected    bool                 `json:"selected,omitempty"`
	Steps       map[int]map[int]bool `json:"steps,omitempty"`
}

// Track stores mixer state and plugin slots for a fixture track.
type Track struct {
	Name             string             `json:"name"`
	Volume           float64            `json:"volume"`
	Pan              float64            `json:"pan"`
	Mute             bool               `json:"mute"`
	Solo             bool               `json:"solo"`
	Sends            map[string]float64 `json:"sends"`
	Plugins          []Plugin           `json:"plugins"`
	Color            string             `json:"color,omitempty"`
	Armed            bool               `json:"armed,omitempty"`
	StereoSep        float64            `json:"stereo_sep,omitempty"`
	PolarityReversed bool               `json:"polarity_reversed,omitempty"`
	SwapChannels     bool               `json:"swap_channels,omitempty"`
	SlotsDisabled    bool               `json:"slots_disabled,omitempty"`
	EQ               []EQBand           `json:"eq,omitempty"`
}

// EQBand stores one band of a mixer track's 3-band EQ in a fixture session.
type EQBand struct {
	Gain      float64 `json:"gain"`
	Frequency float64 `json:"frequency"`
	Bandwidth float64 `json:"bandwidth"`
}

// Plugin stores the controls available in one fixture slot.
type Plugin struct {
	Name   string  `json:"name"`
	Params []Param `json:"params"`
}

// Param stores a fixture control's normalized value and display text.
type Param struct {
	Name    string  `json:"name"`
	Value   float64 `json:"value"`
	Display string  `json:"display"`
}

// Fake keeps session state in memory for tests and demo runs.
type Fake struct {
	mu               sync.Mutex
	session          Session
	history          []Session
	undoDepth        int
	groupSnapshotted bool
	undos            int
	playing          bool
	seen             time.Time
	unconfirmed      bool
	activePattern    int
	patternCount     int
	channelEditors   map[int]bool
	markerCursor     int
	markerTicks      map[int]string
	playbackSpeed    float64
	windows          map[string]*daw.WindowInfo
	hintMsg          string
}

var _ daw.UndoGrouper = (*Fake)(nil)

//go:embed default.json
var defaultSession []byte

// NewFake starts with the default fixture mixer.
func NewFake() *Fake {
	var s Session
	if err := json.Unmarshal(defaultSession, &s); err != nil {
		panic(err)
	}
	return NewSession(s)
}

// NewSession builds a fake with an independent copy of the supplied session.
func NewSession(s Session) *Fake {
	return &Fake{session: cloneSession(s), playing: s.Playing, unconfirmed: s.Unconfirmed, seen: time.Now()}
}

// LoadSession decodes a session from a local fixture file.
func LoadSession(path string) (*Fake, error) {
	b, err := os.ReadFile(path) // #nosec G304 -- The local caller supplies the session fixture path.
	if err != nil {
		return nil, err
	}
	var s Session
	if err = json.Unmarshal(b, &s); err != nil {
		return nil, err
	}
	return NewSession(s), nil
}

func (f *Fake) Parameters() []daw.Parameter {
	return []daw.Parameter{{Name: "volume", Kind: daw.Numeric, Readable: true}, {Name: "pan", Kind: daw.Numeric, Readable: true}, {Name: "mute", Kind: daw.Toggle, Readable: true}, {Name: "solo", Kind: daw.Toggle, Readable: true}, {Name: "send", Kind: daw.Numeric}}
}

func (f *Fake) delay(timeout time.Duration) error {
	d := time.Duration(2+time.Now().UnixNano()%4) * time.Millisecond
	if timeout < d {
		if timeout > 0 {
			time.Sleep(timeout)
		}
		return daw.ErrValueUnknown
	}
	time.Sleep(d)
	return nil
}

func (f *Fake) reply() {
	// The simulated latency is always below this timeout.
	_ = f.delay(time.Second) //nolint:errcheck
}

// BeginUndoGroup collapses subsequent writes into a single undo step until
// the matching EndUndoGroup call.
func (f *Fake) BeginUndoGroup(_ string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.undoDepth++
}

// EndUndoGroup closes the active undo group so future writes snapshot normally.
func (f *Fake) EndUndoGroup() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.undoDepth > 0 {
		f.undoDepth--
		if f.undoDepth == 0 {
			f.groupSnapshotted = false
		}
	}
}

func (f *Fake) snapshot() {
	if f.undoDepth > 0 {
		if f.groupSnapshotted {
			f.seen = time.Now()
			return
		}
		f.groupSnapshotted = true
	}
	f.history = append(f.history, cloneSession(f.session))
	f.seen = time.Now()
}

func (f *Fake) track(n int) (*Track, error) {
	if n < 1 {
		return nil, daw.ErrInvalidTrack
	}
	if n > len(f.session.Tracks) {
		return nil, daw.ErrValueUnknown
	}
	return &f.session.Tracks[n-1], nil
}

func valid(v float64) error {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 1 {
		return daw.ErrValueOutOfRange
	}
	return nil
}

func (f *Fake) SetParam(track int, name string, value any) error {
	switch name {
	case "volume", "pan":
		v, ok := value.(float64)
		if !ok {
			return daw.ErrParamKind
		}
		if name == "volume" {
			return f.SetTrackVolume(track, v)
		}
		return f.SetTrackPan(track, v)
	case "mute", "solo":
		v, ok := value.(bool)
		if !ok {
			return daw.ErrParamKind
		}
		if name == "mute" {
			return f.SetTrackMute(track, v)
		}
		return f.SetTrackSolo(track, v)
	case "send":
		return daw.ErrParamKind
	default:
		return fmt.Errorf("%w %q", daw.ErrUnknownParam, name)
	}
}

func (f *Fake) set(track int, name string, v any) error {
	f.reply()
	f.mu.Lock()
	defer f.mu.Unlock()
	t, err := f.track(track)
	if err != nil {
		return err
	}
	f.snapshot()
	switch name {
	case "volume":
		t.Volume = v.(float64)
	case "pan":
		t.Pan = v.(float64)*2 - 1
	case "mute":
		t.Mute = v.(bool)
	case "solo":
		t.Solo = v.(bool)
	}
	return nil
}

func (f *Fake) SetTrackVolume(t int, v float64) error {
	if t < 1 {
		return daw.ErrInvalidTrack
	}
	if err := valid(v); err != nil {
		return err
	}
	return f.set(t, "volume", v)
}

func (f *Fake) SetTrackPan(t int, v float64) error {
	if t < 1 {
		return daw.ErrInvalidTrack
	}
	if err := valid(v); err != nil {
		return err
	}
	return f.set(t, "pan", v)
}
func (f *Fake) SetTrackMute(t int, v bool) error { return f.set(t, "mute", v) }
func (f *Fake) SetTrackSolo(t int, v bool) error { return f.set(t, "solo", v) }
func (f *Fake) SetTrackSendVolume(t, n int, v float64) error {
	f.reply()
	if t < 1 {
		return daw.ErrInvalidTrack
	}
	if n < 1 {
		return daw.ErrInvalidSend
	}
	if err := valid(v); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	tr, err := f.track(t)
	if err != nil {
		return err
	}
	if _, err = f.track(n); err != nil {
		return err
	}
	f.snapshot()
	if tr.Sends == nil {
		tr.Sends = map[string]float64{}
	}
	tr.Sends[strconv.Itoa(n)] = v
	return nil
}

func (f *Fake) GetParam(n int, name string) (any, error) {
	if f.unconfirmed {
		return nil, daw.ErrValueUnknown
	}
	return f.paramValue(n, name)
}

func (f *Fake) paramValue(n int, name string) (any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t, err := f.track(n)
	if err != nil {
		return nil, err
	}
	switch name {
	case "volume":
		return t.Volume, nil
	case "pan":
		return (t.Pan + 1) / 2, nil
	case "mute":
		return t.Mute, nil
	case "solo":
		return t.Solo, nil
	case "send":
		return nil, daw.ErrNotReadable
	default:
		return nil, daw.ErrUnknownParam
	}
}

func (f *Fake) ReadParam(n int, name string, timeout time.Duration) (any, error) {
	if err := f.delay(timeout); err != nil {
		return nil, err
	}
	return f.paramValue(n, name)
}

func (f *Fake) ConfirmParam(n int, name string, timeout time.Duration) (any, error) {
	if f.unconfirmed {
		return nil, daw.ErrValueUnknown
	}
	return f.ReadParam(n, name, timeout)
}

func (f *Fake) Tracks(timeout time.Duration) ([]daw.Track, error) {
	if err := f.delay(timeout); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	// Sessions that name their first track "Master" model the master
	// themselves; listing a second Master at 0 made models pick either one.
	var out []daw.Track
	if len(f.session.Tracks) == 0 || f.session.Tracks[0].Name != "Master" {
		out = append(out, daw.Track{Number: 0, Name: "Master"})
	}
	for i, t := range f.session.Tracks {
		out = append(out, daw.Track{Number: i + 1, Name: t.Name})
	}
	return out, nil
}

func (f *Fake) Play() error {
	f.reply()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.playing = true
	return nil
}

func (f *Fake) Stop() error {
	f.reply()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.playing = false
	return nil
}

func (f *Fake) Undo() error {
	f.reply()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.undos++
	if len(f.history) > 0 {
		f.session = f.history[len(f.history)-1]
		f.history = f.history[:len(f.history)-1]
	}
	return nil
}

// Undos reports the number of undo operations applied to the fake.
func (f *Fake) Undos() int { f.mu.Lock(); defer f.mu.Unlock(); return f.undos }

func (f *Fake) FXChain(n int, timeout time.Duration) ([]daw.FX, error) {
	if err := f.delay(timeout); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	t, err := f.track(n)
	if err != nil {
		return nil, err
	}
	out := make([]daw.FX, len(t.Plugins))
	for i, p := range t.Plugins {
		out[i] = daw.FX{Number: i + 1, Name: p.Name}
		for j, v := range p.Params {
			kind := daw.KindOfText(v.Display)
			steps := 0
			if kind == "switch" {
				steps = 2
			}
			out[i].Params = append(out[i].Params, daw.FXParam{Number: j + 1, Name: v.Name, Kind: kind, Steps: steps})
		}
	}
	return out, nil
}

func (f *Fake) param(t, x, p int) (*Param, error) {
	if x < 1 || p < 1 {
		return nil, daw.ErrInvalidFX
	}
	tr, err := f.track(t)
	if err != nil {
		return nil, err
	}
	if x > len(tr.Plugins) || p > len(tr.Plugins[x-1].Params) {
		return nil, daw.ErrValueUnknown
	}
	return &tr.Plugins[x-1].Params[p-1], nil
}

func (f *Fake) SetFXParam(t, x, p int, v float64) error {
	f.reply()
	if err := valid(v); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	param, err := f.param(t, x, p)
	if err != nil {
		return err
	}
	f.snapshot()
	param.Value = v
	if daw.KindOfText(param.Display) == "switch" {
		if v >= .5 {
			param.Display = "On"
		} else {
			param.Display = "Off"
		}
	} else {
		param.Display = fmt.Sprintf("%.0f%%", v*100)
	}
	return nil
}

func (f *Fake) GetFXParam(t, x, p int) (float64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	param, err := f.param(t, x, p)
	if err != nil {
		return 0, err
	}
	return param.Value, nil
}

func (f *Fake) ReadFXParam(t, x, p int, timeout time.Duration) (float64, error) {
	if err := f.delay(timeout); err != nil {
		return 0, err
	}
	return f.GetFXParam(t, x, p)
}

func (f *Fake) ConfirmFXParam(t, x, p int, timeout time.Duration) (float64, error) {
	return f.ReadFXParam(t, x, p, timeout)
}
func (f *Fake) LastSeen() time.Time              { f.mu.Lock(); defer f.mu.Unlock(); return f.seen }
func (f *Fake) Probe(timeout time.Duration) bool { return f.delay(timeout) == nil }

func (f *Fake) ReadTrackSendVolume(track, destination int, timeout time.Duration) (float64, error) {
	state, err := f.ReadSendState(track, destination, timeout)
	return state.Value, err
}

func (f *Fake) RemoveSend(track, destination int) error {
	if destination < 1 {
		return daw.ErrInvalidSend
	}
	f.reply()
	f.mu.Lock()
	defer f.mu.Unlock()
	source, err := f.track(track)
	if err != nil {
		return err
	}
	if _, err = f.track(destination); err != nil {
		return err
	}
	f.snapshot()
	delete(source.Sends, strconv.Itoa(destination))
	return nil
}

func (f *Fake) ReadSendState(track, destination int, timeout time.Duration) (daw.SendState, error) {
	if destination < 1 {
		return daw.SendState{}, daw.ErrInvalidSend
	}
	if err := f.delay(timeout); err != nil {
		return daw.SendState{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	source, err := f.track(track)
	if err != nil {
		return daw.SendState{}, err
	}
	if _, err = f.track(destination); err != nil {
		return daw.SendState{}, err
	}
	value, routed := source.Sends[strconv.Itoa(destination)]
	return daw.SendState{Routed: routed, Value: value}, nil
}

func (f *Fake) VersionInfo(timeout time.Duration) (daw.VersionInfo, error) {
	if err := f.delay(timeout); err != nil {
		return daw.VersionInfo{}, err
	}
	return daw.VersionInfo{FLVersion: "Simulated FL Studio", ScriptingAPI: 45}, nil
}

func (f *Fake) TransportState(timeout time.Duration) (daw.TransportState, error) {
	if err := f.delay(timeout); err != nil {
		return daw.TransportState{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	mode := f.session.LoopMode
	if mode == "" {
		mode = daw.LoopSong
	}
	tempo := f.session.TempoBPM
	if tempo == 0 {
		tempo = 120
	}
	return daw.TransportState{
		PositionTicks: f.session.PositionTicks,
		PPQ:           fakePPQ,
		Bar:           daw.BarFromTicks(f.session.PositionTicks, fakePPQ),
		Playing:       f.playing,
		Position:      f.session.Position,
		LoopMode:      mode,
		Recording:     f.session.Recording,
		TempoBPM:      tempo,
		Metronome:     f.session.Metronome,
		Precount:      f.session.Precount,
	}, nil
}

func (f *Fake) ReadVolumeDB(track int, timeout time.Duration) (float64, error) {
	v, err := f.ReadParam(track, "volume", timeout)
	if err != nil {
		return 0, err
	}
	return daw.VolumeDB(v.(float64)), nil
}

// Export returns an independent copy of the complete simulated session.
func (f *Fake) Export() (Session, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return cloneSession(f.session), f.playing
}
