package daw_test

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/winterstim/tonelab/internal/agent"
	"github.com/winterstim/tonelab/internal/daw"
	"github.com/winterstim/tonelab/internal/daw/dawtest"
	"github.com/winterstim/tonelab/internal/midi"
)

// fakeFL stands for the bridge script inside FL Studio, on the same Link
// the real port implements: one JSON object per sysex, ids echoed, ASCII
// only. It applies mutes and solos one tick late, as FL does (measured:
// a read straight after the set can still show the old value), and
// answers volume at once. Effects sit in numbered slots with gaps.
type fakeFL struct {
	blocked bool // FL refuses script calls while a dialog is open
	playing bool
	routes  map[[2]int]float64
	mu      sync.Mutex
	in      chan []byte
	tracks  []string
	volume  []float64
	pan     []float64
	mute    []bool
	solo    []bool
	slots   map[int]map[int]fakeFLPlugin
	// generators are instruments in the channel rack, keyed by channel,
	// each routed to a mixer track.
	generators map[int]fakeFLGenerator
	sent       []string
	tick       time.Duration
	closed     bool
	undo       []func()
	channels   []fakeFLChannel
	pattern    int
	patterns   int
	patList    []fakeFLPattern
	plTracks   []fakeFLPlaylistTrack
	markers    []string
	markerIdx  int
	position   float64
	loopMode   string
	speed      float64
	recording  bool
	tempoBPM   float64
	metronome  bool
	precount   bool
	trColor    []int
	trArmed    []bool
	trStereo   []float64
	trPolarity []bool
	trSwap     []bool
	trSlotsOff []bool
	trEQ       [][3]fakeFLEQ
	windows    map[string]*daw.WindowInfo
	hintMsg    string
}

type fakeFLEQ struct {
	gain float64
	freq float64
	bw   float64
}

type fakeFLPlaylistTrack struct {
	name     string
	color    int
	muted    bool
	soloed   bool
	selected bool
}

type fakeFLPattern struct {
	name     string
	length   int
	color    int
	selected bool
}

type fakeFLChannel struct {
	name        string
	ctype       int
	targetTrack int
	color       int
	volume      float64
	pan         float64
	pitch       float64
	cents       int
	muted       bool
	soloed      bool
	selected    bool
	steps       map[int]map[int]bool
}

type fakeFLGenerator struct {
	to     int
	plugin fakeFLPlugin
}

type fakeFLPlugin struct {
	name   string
	params []string
	values []float64
	strs   []string
}

func newFakeFL() *fakeFL {
	return &fakeFL{
		in:     make(chan []byte, 64),
		tracks: []string{"Master", "Insert 1", "Insert 2", "Insert 3"},
		volume: []float64{0.8, 0.8, 0.8, 0.8},
		pan:    []float64{0, 0, 0, 0},
		mute:   make([]bool, 4),
		solo:   make([]bool, 4),
		slots: map[int]map[int]fakeFLPlugin{
			1: {
				2: {name: "Fruity Reeverb 2", params: []string{"Room size", "Wet", "Bypass"}, values: []float64{0.5, 0.3, 0}, strs: []string{"50%", "-10.5 dB", "Off"}},
				7: {name: "Emphasizer", params: []string{"Emphasis", "Clipping"}, values: []float64{0.5, 0}, strs: []string{"50%", "Hard"}},
				// A wrapped plugin as FL's wrapper reports it: one named
				// control among nameless ones, then the wrapper's MIDI map.
				9: {name: "AUReverb2", params: []string{"", "", "legacy mode", "", "MIDI CC #0 (Bank select MSB)", "MIDI Channel 1 Aftertouch"}, values: []float64{0.5, 1, 1, 0, 0, 0}, strs: []string{"0.50", "1.00", "1.00", "", "", ""}},
			},
		},
		generators: map[int]fakeFLGenerator{
			3: {to: 1, plugin: fakeFLPlugin{name: "Ample Guitar LP", params: []string{"M-Mic 1 Vol", "M-Pan"}, values: []float64{0.6, 0.5}, strs: []string{"0.60", "-0.00"}}},
			4: {to: 2, plugin: fakeFLPlugin{name: "FLEX", params: []string{"Tone"}, values: []float64{0.66}, strs: []string{"66%"}}},
		},
		channels: []fakeFLChannel{
			{name: "Kick", ctype: 0, targetTrack: 1, color: 0x336699, volume: 0.78125, steps: map[int]map[int]bool{}},
			{name: "FLEX", ctype: 2, targetTrack: 2, color: 0x996633, volume: 0.8, steps: map[int]map[int]bool{}},
		},
		pattern:  1,
		patterns: 2,
		patList: []fakeFLPattern{
			{name: "Pattern 1", length: 16, color: 0xFA7C5C, selected: true},
			{name: "Chorus", length: 32, color: 0x5C5CFA},
		},
		plTracks: []fakeFLPlaylistTrack{
			{name: "Track 1", color: 0x80786E},
			{name: "Drums", color: 0x3344AA},
		},
		markers:    []string{"Intro", "Drop"},
		loopMode:   daw.LoopSong,
		speed:      1.0,
		tempoBPM:   120.0,
		trColor:    make([]int, 4),
		trArmed:    make([]bool, 4),
		trStereo:   make([]float64, 4),
		trPolarity: make([]bool, 4),
		trSwap:     make([]bool, 4),
		trSlotsOff: make([]bool, 4),
		trEQ: func() [][3]fakeFLEQ {
			rows := make([][3]fakeFLEQ, 4)
			for i := range rows {
				rows[i] = [3]fakeFLEQ{{0.5, 0.25, 0.5}, {0.5, 0.5, 0.5}, {0.5, 0.75, 0.5}}
			}
			return rows
		}(),
		tick: 5 * time.Millisecond,
	}
}

// pluginAt resolves FL's (index, slot) addressing: slot -1 is a channel's
// instrument, otherwise a mixer track's effect slot.
func (f *fakeFL) pluginAt(index, slot int) (*fakeFLPlugin, bool) {
	if slot < 0 {
		g, ok := f.generators[index]
		if !ok {
			return nil, false
		}
		return &g.plugin, true
	}
	p, ok := f.slots[index][slot]
	if !ok {
		return nil, false
	}
	return &p, true
}

func (f *fakeFL) Messages() <-chan []byte { return f.in }
func (f *fakeFL) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.closed {
		f.closed = true
		close(f.in)
	}
	return nil
}

func (f *fakeFL) Send(message []byte) error {
	if message[0] != midi.SysExStart || message[1] != 0x7D || message[len(message)-1] != midi.SysExEnd {
		return nil
	}
	for _, b := range message {
		if b >= 0x80 && b != midi.SysExStart && b != midi.SysExEnd {
			panic("eight-bit byte inside sysex")
		}
	}
	var request map[string]any
	if err := json.Unmarshal(message[2:len(message)-1], &request); err != nil {
		return err
	}
	f.mu.Lock()
	f.sent = append(f.sent, request["op"].(string))
	body := f.handle(request)
	f.mu.Unlock()
	body["id"] = request["id"]
	out, err := daw.ASCIIForTest(body)
	if err != nil {
		return err
	}
	go func() {
		time.Sleep(time.Millisecond)
		f.mu.Lock()
		defer f.mu.Unlock()
		if !f.closed {
			f.in <- append(append([]byte{midi.SysExStart, 0x7D}, out...), midi.SysExEnd)
		}
	}()
	return nil
}

func (f *fakeFL) later(apply func()) {
	go func() {
		time.Sleep(f.tick)
		f.mu.Lock()
		apply()
		f.mu.Unlock()
	}()
}

func (f *fakeFL) handle(r map[string]any) map[string]any {
	if f.blocked {
		return map[string]any{"error": "Operation unsafe at current time"}
	}
	num := func(k string) int { v, _ := r[k].(float64); return int(v) }
	switch r["op"] {
	case "ping":
		return map[string]any{"ok": true, "fl_version": "FL Studio test protocol", "scripting_api": 45}
	case "tracks":
		var list []map[string]any
		for i := 0; i < len(f.tracks); i++ {
			list = append(list, map[string]any{"n": i, "name": f.tracks[i]})
		}
		return map[string]any{"tracks": list}
	case "play", "stop":
		f.playing = r["op"] == "play"
		return map[string]any{"ok": true}
	case "transport_state":
		return map[string]any{
			"playing":   f.playing,
			"position":  f.position,
			"loop_mode": f.loopMode,
			"recording": f.recording,
			"tempo_bpm": f.tempoBPM,
			"metronome": f.metronome,
			"precount":  f.precount,
		}

	case "undo":
		if len(f.undo) > 0 {
			f.undo[len(f.undo)-1]()
			f.undo = f.undo[:len(f.undo)-1]
		}
		return map[string]any{"ok": true}
	}
	if op, _ := r["op"].(string); strings.HasPrefix(op, "ch") {
		return f.handleChannels(op, r)
	}
	if op, _ := r["op"].(string); strings.HasPrefix(op, "pat") {
		return f.handlePatterns(op, r)
	}
	if op, _ := r["op"].(string); strings.HasPrefix(op, "plug") {
		return f.handlePluginControl(op, r)
	}
	if op, _ := r["op"].(string); strings.HasPrefix(op, "ui") {
		return f.handleUI(op, r)
	}
	if op, _ := r["op"].(string); strings.HasPrefix(op, "pl") {
		return f.handlePlaylist(op, r)
	}
	if op, _ := r["op"].(string); strings.HasPrefix(op, "marker") {
		return f.handleMarkers(op, r)
	}
	if op, _ := r["op"].(string); strings.HasPrefix(op, "trset_") {
		return f.handleTransportSet(op, r)
	}
	track := num("track")
	if track < 0 || track >= len(f.tracks) {
		return map[string]any{"error": "no such track"}
	}
	if op, _ := r["op"].(string); strings.HasPrefix(op, "mix") {
		return f.handleMixerExtra(op, track, r)
	}
	switch r["op"] {
	case "get":
		switch r["name"] {
		case "volume_db":
			return map[string]any{"value": daw.VolumeDB(f.volume[track]) + .048792839}
		case "volume":
			return map[string]any{"value": f.volume[track]}
		case "pan":
			return map[string]any{"value": f.pan[track]}
		case "mute":
			return map[string]any{"value": boolNum(f.mute[track])}
		case "solo":
			return map[string]any{"value": boolNum(f.solo[track])}
		}
		return map[string]any{"error": "no such parameter"}
	case "set":
		v, _ := r["value"].(float64)
		on, _ := r["value"].(bool)
		switch r["name"] {
		case "volume":
			old := f.volume[track]
			f.undo = append(f.undo, func() { f.volume[track] = old })
			f.volume[track] = v
		case "pan":
			f.pan[track] = v
		case "mute":
			f.later(func() { f.mute[track] = on })
		case "solo":
			f.later(func() { f.solo[track] = on })
		default:
			return map[string]any{"error": "no such parameter"}
		}
		return map[string]any{"ok": true}
	case "routeget":
		to := int(r["to"].(float64))
		value, routed := f.routes[[2]int{track, to}]
		return map[string]any{"value": value, "routed": routed}
	case "routeremove":
		delete(f.routes, [2]int{track, int(r["to"].(float64))})
		return map[string]any{"ok": true}
	case "route":
		to := int(r["to"].(float64))
		key := [2]int{track, to}
		if f.routes == nil {
			f.routes = make(map[[2]int]float64)
		}
		before := f.routes[key]
		f.undo = append(f.undo, func() { f.routes[key] = before })
		f.routes[key] = r["value"].(float64)
		return map[string]any{"ok": true}
	case "fx":
		var chain []map[string]any
		for c := 0; c < 8; c++ {
			if g, ok := f.generators[c]; ok && g.to == track {
				chain = append(chain, map[string]any{"channel": c, "slot": -1, "name": g.plugin.name, "count": len(g.plugin.params)})
			}
		}
		for slot := 0; slot < 10; slot++ {
			p, ok := f.slots[track][slot]
			if !ok {
				continue
			}
			chain = append(chain, map[string]any{"channel": track, "slot": slot, "name": p.name, "count": len(p.params)})
		}
		return map[string]any{"fx": chain}
	}
	index := track
	if _, given := r["channel"]; given {
		index = num("channel")
	}
	p, ok := f.pluginAt(index, num("slot"))
	if r["op"] == "params" {
		if !ok {
			return map[string]any{"error": "no such effect"}
		}
		from, n := num("from"), num("n")
		var page [][]any
		for i := from; i < len(p.params) && i < from+n; i++ {
			page = append(page, []any{i, p.params[i], p.strs[i]})
		}
		return map[string]any{"params": page}
	}
	param := num("param")
	if !ok || param < 0 || param >= len(p.params) {
		return map[string]any{"error": "no such effect parameter"}
	}
	switch r["op"] {
	case "fxget":
		return map[string]any{"value": p.values[param], "str": p.strs[param]}
	case "fxset":
		v, _ := r["value"].(float64)
		old := p.values[param]
		f.undo = append(f.undo, func() { p.values[param] = old })
		p.values[param] = v
		return map[string]any{"ok": true}
	}
	return map[string]any{"error": "unknown op"}
}

func boolNum(on bool) int {
	if on {
		return 1
	}
	return 0
}

func newFL(t *testing.T) (*daw.FLStudio, *fakeFL) {
	t.Helper()
	fake := newFakeFL()
	fl := daw.NewFLStudio(fake)
	t.Cleanup(func() {
		if err := fl.Close(); err != nil {
			t.Error(err)
		}
	})
	return fl, fake
}

func TestFLStudioMeetsTheClientContract(t *testing.T) {
	fl, _ := newFL(t)
	dawtest.AssertClientContract(t, fl)
	dawtest.AssertStateContract(t, fl)
}

func TestTrackListContract(t *testing.T) {
	fl, _ := newFL(t)
	type trackLister interface {
		Tracks(time.Duration) ([]daw.Track, error)
	}
	for name, b := range map[string]trackLister{"FL protocol": fl, "session fake": dawtest.NewFake()} {
		t.Run(name, func(t *testing.T) {
			tracks, err := b.Tracks(time.Second)
			if err != nil || len(tracks) < 2 || tracks[0] != (daw.Track{Number: 0, Name: "Master"}) {
				t.Fatalf("tracks: %v, %v", tracks, err)
			}
			for i, track := range tracks {
				if track.Number != i || track.Name == "" {
					t.Fatalf("unexpected track: %+v", track)
				}
			}
		})
	}
}

func TestFLStudioPanIsTranslated(t *testing.T) {
	fl, fake := newFL(t)
	if err := fl.SetTrackPan(2, 0.25); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	fake.mu.Lock()
	raw := fake.pan[2]
	fake.mu.Unlock()
	if raw != -0.5 {
		t.Fatalf("FL should receive -0.5, got %v", raw)
	}
	if v, err := fl.ConfirmParam(2, "pan", time.Second); err != nil || v != 0.25 {
		t.Fatalf("expected 0.25 back, got %v, %v", v, err)
	}
}

// A mute lands on FL's tick, so a confirmation that read once would report
// the value from before the set. It reads until FL agrees.
func TestFLStudioConfirmsAToggleAfterFLsTick(t *testing.T) {
	fl, _ := newFL(t)
	if err := fl.SetTrackMute(1, true); err != nil {
		t.Fatal(err)
	}
	if v, err := fl.ConfirmParam(1, "mute", time.Second); err != nil || v != true {
		t.Fatalf("expected true once FL applied it, got %v, %v", v, err)
	}
	// A plain read reports whatever FL has now, without waiting on anything.
	if v, err := fl.ReadParam(1, "mute", time.Second); err != nil || v != true {
		t.Fatalf("read: %v, %v", v, err)
	}
}

func TestFLStudioConfirmReportsFLsAccountWhenTheSetDidNotLand(t *testing.T) {
	fl, fake := newFL(t)
	fake.tick = time.Second
	if err := fl.SetTrackSolo(1, true); err != nil {
		t.Fatal(err)
	}
	v, err := fl.ConfirmParam(1, "solo", 50*time.Millisecond)
	if err != nil || v != false {
		t.Fatalf("a set FL has not applied is reported as FL sees it, got %v, %v", v, err)
	}
}

// FL numbers effects by slot and leaves gaps; the chain is numbered
// without them, and a write by chain number reaches the right slot.
func TestFLStudioChainHidesSlotGaps(t *testing.T) {
	fl, fake := newFL(t)
	chain, err := fl.FXChain(1, time.Second)
	if err != nil || len(chain) != 4 {
		t.Fatalf("got %v, %v", chain, err)
	}
	// The instrument routed to the track comes first, as it would sit
	// first in a chain elsewhere; it lives in the channel rack in FL.
	if chain[0].Number != 1 || chain[0].Name != "Ample Guitar LP" || chain[1].Name != "Fruity Reeverb 2" || chain[2].Name != "Emphasizer" {
		t.Fatalf("chain numbered by position with the instrument first, got %+v", chain)
	}
	if err := fl.SetFXParam(1, 1, 1, 0.8); err != nil {
		t.Fatal(err)
	}
	if v, err := fl.ConfirmFXParam(1, 1, 1, time.Second); err != nil || v != 0.8 {
		t.Fatalf("expected 0.8 on the instrument's first control, got %v, %v", v, err)
	}
	fake.mu.Lock()
	gen := fake.generators[3].plugin.values[0]
	fake.mu.Unlock()
	if gen != 0.8 {
		t.Fatalf("fx 1 must reach channel 3's instrument, it holds %v", gen)
	}
	if wrapped := chain[3]; len(wrapped.Params) != 1 || wrapped.Params[0].Number != 3 || wrapped.Params[0].Name != "legacy mode" {
		t.Fatalf("a wrapped plugin keeps its one named control under FL's own number, got %+v", wrapped.Params)
	}
	if err := fl.SetFXParam(1, 4, 3, 0.7); err != nil {
		t.Fatalf("writing by FL's number: %v", err)
	}
	if v, err := fl.ConfirmFXParam(1, 4, 3, time.Second); err != nil || v != 0.7 {
		t.Fatalf("expected 0.7 on the named control, got %v, %v", v, err)
	}
	if chain[1].Params[2].Kind != "switch" || chain[1].Params[1].Kind != "" || chain[2].Params[1].Kind != "discrete" {
		t.Fatalf("kinds from readouts: %+v %+v", chain[1].Params, chain[2].Params)
	}
	if err := fl.SetFXParam(1, 3, 1, 0.9); err != nil {
		t.Fatal(err)
	}
	if v, err := fl.ConfirmFXParam(1, 3, 1, time.Second); err != nil || v != 0.9 {
		t.Fatalf("expected 0.9 from Emphasizer, got %v, %v", v, err)
	}
	fake.mu.Lock()
	landed := fake.slots[1][7].values[0]
	fake.mu.Unlock()
	if landed != 0.9 {
		t.Fatalf("fx 3 must map to slot 7, slot 7 holds %v", landed)
	}
	if err := fl.SetFXParam(1, 5, 1, 0.5); err == nil {
		t.Fatal("an effect beyond the chain must be refused, not sent to a slot")
	}
	if chain, err := fl.FXChain(3, time.Second); err != nil || len(chain) != 0 {
		t.Fatalf("an empty track is an empty chain, not an error: %v, %v", chain, err)
	}
}

func TestFLStudioSilenceIsAnError(t *testing.T) {
	fake := newFakeFL()
	fake.closed = true
	close(fake.in)
	fl := daw.NewFLStudio(fake)
	if _, err := fl.ReadParam(1, "volume", 30*time.Millisecond); err == nil {
		t.Fatal("no reply must be an error, not a stale number")
	}
	if fl.Probe(30 * time.Millisecond) {
		t.Fatal("a silent FL is not alive")
	}
}

func TestFLStudioSpeaksASCIIOnly(t *testing.T) {
	fl, fake := newFL(t)
	fake.tracks[1] = "Größe"
	// The fake panics on an eight-bit byte; the request carrying a name
	// would be the set, which never carries one, so check the encoder itself.
	tracks, err := fl.Tracks(time.Second)
	if err != nil || tracks[1].Name != "Größe" {
		t.Fatalf("a non-ASCII name must survive the seven-bit channel, got %v, %v", tracks, err)
	}
	if encoded, err := daw.ASCIIForTest(map[string]any{"name": "Größe"}); err != nil {
		t.Fatal(err)
	} else if !strings.Contains(string(encoded), "\\u00f6") {
		t.Fatal("runes above 127 must be escaped")
	}
}

func TestFLSendLevelReadBack(t *testing.T) {
	fl, _ := newFL(t)
	if err := fl.SetTrackSendVolume(1, 2, .35); err != nil {
		t.Fatal(err)
	}
	got, err := fl.ReadTrackSendVolume(1, 2, time.Second)
	if err != nil || got != .35 {
		t.Fatalf("route level = %v, %v", got, err)
	}
}

func TestMixerJournalContract(t *testing.T) {
	fl, _ := newFL(t)
	for name, backend := range map[string]daw.Client{"FL protocol": fl, "session fake": dawtest.NewFake()} {
		t.Run(name, func(t *testing.T) {
			tools := agent.NewTools(backend)
			call := func(name, args string) any {
				t.Helper()
				r := tools.Call(name, json.RawMessage(args))
				if r.Error != nil {
					t.Fatalf("%s: %+v", name, r.Error)
				}
				return r.Value
			}
			const pan = `{"track_id":1,"param_name":"pan"}`
			const volume = `{"track_id":1,"param_name":"volume"}`
			initialPan := call("get_param", pan)
			initialVolume := call("get_param", volume)
			call("set_param", `{"track_id":1,"param_name":"pan","value":0.25}`)
			call("set_param", `{"track_id":1,"param_name":"volume","value":0.2}`)
			if got := call("undo", "{}").(map[string]any)["confirmed"]; got != true {
				t.Fatalf("volume undo: %v", got)
			}
			if got := call("get_param", volume); got != initialVolume {
				t.Fatalf("volume: %v", got)
			}
			if got := call("get_param", pan); got != 0.25 {
				t.Fatalf("pan reverted prematurely: %v", got)
			}
			if got := call("undo", "{}").(map[string]any)["confirmed"]; got != true {
				t.Fatalf("pan undo: %v", got)
			}
			if got := call("get_param", pan); got != initialPan {
				t.Fatalf("pan: %v", got)
			}
		})
	}
}

func TestSendAndPluginJournalContract(t *testing.T) {
	fl, _ := newFL(t)
	for name, backend := range map[string]daw.Client{"FL protocol": fl, "session fake": dawtest.NewFake()} {
		t.Run(name, func(t *testing.T) {
			tools := agent.NewTools(backend)
			owner, other := new(agent.UndoSession), new(agent.UndoSession)
			base := owner.Context(t.Context())
			group := agent.ScriptWrites(base, "script")
			call := func(ctx context.Context, name, args string) agent.Result {
				t.Helper()
				r := tools.CallContext(ctx, name, json.RawMessage(args))
				if r.Error != nil {
					t.Fatalf("%s: %+v", name, r.Error)
				}
				return r
			}
			const send = `{"track_id":1,"destination":2}`
			const fx = `{"track_id":1,"fx_id":1,"param_id":1}`
			beforeSend := call(base, "get_send_level", send).Value
			beforeFX := call(base, "get_fx_param", fx).Value
			call(group, "set_send_level", `{"track_id":1,"destination":2,"db":-6}`)
			call(group, "set_fx_param", `{"track_id":1,"fx_id":1,"param_id":1,"value":0.19}`)
			if r := tools.CallContext(other.Context(t.Context()), "undo", json.RawMessage("{}")); r.Error == nil {
				t.Fatal("other session could undo")
			}
			if got := call(base, "undo", "{}").Value.(map[string]any)["confirmed"]; got != true {
				t.Fatalf("undo: %v", got)
			}
			if got := call(base, "get_send_level", send).Value; got != beforeSend {
				t.Fatalf("send: %v", got)
			}
			if got := call(base, "get_fx_param", fx).Value; !reflect.DeepEqual(got, beforeFX) {
				t.Fatalf("fx: %v, want %v", got, beforeFX)
			}
		})
	}
}

func TestSendRoutingContract(t *testing.T) {
	fl, _ := newFL(t)
	type routing interface {
		ReadSendState(int, int, time.Duration) (daw.SendState, error)
		SetTrackSendVolume(int, int, float64) error
		RemoveSend(int, int) error
	}
	for name, b := range map[string]routing{"FL protocol": fl, "session fake": dawtest.NewFake()} {
		t.Run(name, func(t *testing.T) {
			check := func(want daw.SendState) {
				t.Helper()
				got, err := b.ReadSendState(2, 1, time.Second)
				if err != nil || got != want {
					t.Fatalf("got %+v, %v; want %+v", got, err, want)
				}
			}
			check(daw.SendState{})
			if err := b.SetTrackSendVolume(2, 1, .5); err != nil {
				t.Fatal(err)
			}
			check(daw.SendState{Routed: true, Value: .5})
			if err := b.RemoveSend(2, 1); err != nil {
				t.Fatal(err)
			}
			check(daw.SendState{})
		})
	}
}

func TestVolumeCalibrationContract(t *testing.T) {
	fl, _ := newFL(t)
	type mixer interface {
		SetTrackVolume(int, float64) error
		ReadParam(int, string, time.Duration) (any, error)
	}
	for name, b := range map[string]mixer{"FL protocol": fl, "session fake": dawtest.NewFake()} {
		t.Run(name, func(t *testing.T) {
			for db, want := range map[float64]float64{-6: .6, 0: .8, 5.6: 1, -7: .568} {
				value, err := daw.VolumeFromDB(db)
				if err != nil || math.Abs(value-want) > 1e-6 {
					t.Fatalf("conversion at %v: %v, %v", db, value, err)
				}
				if err := b.SetTrackVolume(1, value); err != nil {
					t.Fatal(err)
				}
				got, err := b.ReadParam(1, "volume", time.Second)
				if err != nil || math.Abs(daw.VolumeDB(got.(float64))-db) > 1e-6 {
					t.Fatalf("read %v, %v", got, err)
				}
			}
		})
	}
}

func TestVersionReportContract(t *testing.T) {
	fl, _ := newFL(t)
	type versionSource interface {
		VersionInfo(time.Duration) (daw.VersionInfo, error)
	}
	for name, b := range map[string]versionSource{"FL protocol": fl, "session fake": dawtest.NewFake()} {
		t.Run(name, func(t *testing.T) {
			got, err := b.VersionInfo(time.Second)
			if err != nil || got.FLVersion == "" || got.ScriptingAPI != 45 {
				t.Fatalf("version: %+v, %v", got, err)
			}
		})
	}
}

func TestTransportStateContract(t *testing.T) {
	fl, _ := newFL(t)
	type transport interface {
		Play() error
		Stop() error
		TransportState(time.Duration) (daw.TransportState, error)
	}
	for name, b := range map[string]transport{"FL protocol": fl, "session fake": dawtest.NewFake()} {
		t.Run(name, func(t *testing.T) {
			for _, playing := range []bool{true, false} {
				action := b.Stop
				if playing {
					action = b.Play
				}
				if err := action(); err != nil {
					t.Fatal(err)
				}
				state, err := b.TransportState(time.Second)
				if err != nil || state.Playing != playing {
					t.Fatalf("transport: %+v, %v", state, err)
				}
			}
		})
	}
}

func TestNativeDBWriteContract(t *testing.T) {
	fl, _ := newFL(t)
	for name, b := range map[string]daw.Client{"FL protocol": fl, "session fake": dawtest.NewFake()} {
		t.Run(name, func(t *testing.T) {
			tools := agent.NewTools(b)
			result := tools.Call("set_param", json.RawMessage(`{"track_id":1,"param_name":"volume","value":0.6,"db":-6}`))
			if result.Error != nil || result.Value.(agent.Applied).Confirmed == nil {
				t.Fatalf("write: %+v", result)
			}
			db, err := b.(interface {
				ReadVolumeDB(int, time.Duration) (float64, error)
			}).ReadVolumeDB(1, time.Second)
			if err != nil || math.Abs(db+6) > .01 {
				t.Fatalf("actual: %v dB, %v", db, err)
			}
		})
	}
}

func TestFLStudioReportsAnOpenDialog(t *testing.T) {
	t.Parallel()
	client, fl := newFL(t)
	fl.blocked = true
	_, err := client.GetParam(1, "volume")
	if !errors.Is(err, daw.ErrDAWBlocked) {
		t.Fatalf("got %v, want ErrDAWBlocked so the agent tells the user to close the FL dialog", err)
	}
}
