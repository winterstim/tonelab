package mcpserver_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/winterstim/tonelab/internal/agent"
	"github.com/winterstim/tonelab/internal/daw/dawtest"
	"github.com/winterstim/tonelab/internal/mcpserver"
)

func TestMCPUndoWindow(t *testing.T) {
	for _, scenario := range []string{"burst", "gap", "after undo", "separate sessions"} {
		t.Run(scenario, func(t *testing.T) {
			now := time.Unix(1000, 0)
			fake := dawtest.NewFake()
			initialVolume, fixtureErr := fake.GetParam(1, "volume")
			if fixtureErr != nil {
				t.Fatal(fixtureErr)
			}
			initialPan, fixtureErr := fake.GetParam(1, "pan")
			if fixtureErr != nil {
				t.Fatal(fixtureErr)
			}
			server := mcpserver.New(agent.NewTools(fake), mcpserver.Options{Now: func() time.Time { return now }})
			connect := func() *mcp.ClientSession {
				t.Helper()
				ctx := t.Context()
				a, b := mcp.NewInMemoryTransports()
				ss, err := server.Connect(ctx, a, nil)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					if err := ss.Close(); err != nil {
						t.Error(err)
					}
				})
				cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, b, nil)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					if err := cs.Close(); err != nil {
						t.Error(err)
					}
				})
				return cs
			}
			first := connect()
			second := first
			if scenario == "separate sessions" {
				second = connect()
			}
			write := func(client *mcp.ClientSession, param string, value float64) {
				t.Helper()
				if r, failed := callTool(t, client, "set_param", map[string]any{"track_id": 1, "param_name": param, "value": value}); failed {
					t.Fatal(r.Error)
				}
			}
			undo := func(client *mcp.ClientSession) {
				t.Helper()
				r, failed := callTool(t, client, "undo", nil)
				restored, ok := r.Value.(map[string]any)
				if failed || !ok || restored["confirmed"] != true {
					t.Fatalf("undo: %+v", r)
				}
			}
			check := func(volume, pan any) {
				t.Helper()
				gotVolume, fixtureErr := fake.GetParam(1, "volume")
				if fixtureErr != nil {
					t.Fatal(fixtureErr)
				}
				gotPan, fixtureErr := fake.GetParam(1, "pan")
				if fixtureErr != nil {
					t.Fatal(fixtureErr)
				}
				if gotVolume != volume || gotPan != pan {
					t.Fatalf("volume/pan %v/%v, want %v/%v", gotVolume, gotPan, volume, pan)
				}
			}
			write(first, "volume", .23)
			if scenario == "after undo" {
				undo(first)
				check(initialVolume, initialPan)
			}
			now = now.Add(2 * time.Second)
			if scenario == "gap" {
				now = now.Add(13 * time.Second)
			}
			write(second, "pan", .32)
			undo(second)
			if scenario == "gap" || scenario == "separate sessions" {
				check(.23, initialPan)
				undo(first)
			}
			check(initialVolume, initialPan)
		})
	}
}

func TestMCPUndoWindowGroupsEveryWriteTool(t *testing.T) {
	t.Parallel()
	now := time.Unix(1000, 0)
	fake := dawtest.NewFake()
	server := mcpserver.New(agent.NewTools(fake), mcpserver.Options{Now: func() time.Time { return now }})
	ctx := t.Context()
	a, b := mcp.NewInMemoryTransports()
	ss, err := server.Connect(ctx, a, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := ss.Close(); err != nil {
			t.Error(err)
		}
	})
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, b, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := cs.Close(); err != nil {
			t.Error(err)
		}
	})

	initialVolume, err := fake.GetParam(1, "volume")
	if err != nil {
		t.Fatal(err)
	}
	if r, failed := callTool(t, cs, "set_param", map[string]any{"track_id": 1, "param_name": "volume", "value": .23}); failed {
		t.Fatal(r.Error)
	}
	now = now.Add(2 * time.Second)
	if r, failed := callTool(t, cs, "channel", map[string]any{"action": "mute", "channel_id": 1, "enabled": true}); failed {
		t.Fatal(r.Error)
	}
	if r, failed := callTool(t, cs, "undo", nil); failed {
		t.Fatal(r.Error)
	}
	got, err := fake.GetParam(1, "volume")
	if err != nil {
		t.Fatal(err)
	}
	if got != initialVolume {
		t.Fatalf("volume %v after undo, want %v: the channel write started its own group", got, initialVolume)
	}
}

// The unnamed-track limit is per request: a burst of calls shares one
// budget, and a host call after a quiet gap starts a fresh one.
func TestMCPUnnamedTrackLimitResetsPerRequest(t *testing.T) {
	t.Parallel()
	now := time.Unix(1000, 0)
	tracks := make([]dawtest.Track, 0, 8)
	for track := 1; track <= 8; track++ {
		tracks = append(tracks, dawtest.Track{Name: fmt.Sprintf("Insert %d", track), Volume: 0.8})
	}
	fake := dawtest.NewSession(dawtest.Session{Tracks: tracks})
	server := mcpserver.New(agent.NewTools(fake), mcpserver.Options{Now: func() time.Time { return now }})
	ctx := t.Context()
	a, b := mcp.NewInMemoryTransports()
	ss, err := server.Connect(ctx, a, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := ss.Close(); err != nil {
			t.Error(err)
		}
	})
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, b, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := cs.Close(); err != nil {
			t.Error(err)
		}
	})
	mute := func(track int) (agent.Result, bool) {
		return callTool(t, cs, "set_param", map[string]any{"track_id": track, "param_name": "mute", "value": true})
	}
	for track := 1; track <= 4; track++ {
		if r, failed := mute(track); failed {
			t.Fatalf("track %d: %+v", track, r.Error)
		}
	}
	if r, failed := mute(5); !failed || r.Error == nil || r.Error.Code != "unnamed_track_limit" {
		t.Fatalf("fifth unnamed track in one request must be stopped, got %+v", r)
	}
	now = now.Add(time.Minute)
	if r, failed := mute(6); failed {
		t.Fatalf("a new request must get a fresh limit, got %+v", r.Error)
	}
}
