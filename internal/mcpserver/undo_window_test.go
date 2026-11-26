package mcpserver_test

import (
	"context"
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
			initialVolume, _ := fake.GetParam(1, "volume")
			initialPan, _ := fake.GetParam(1, "pan")
			server := mcpserver.New(agent.NewTools(fake), mcpserver.Options{Now: func() time.Time { return now }})
			connect := func() *mcp.ClientSession {
				t.Helper()
				ctx := context.Background()
				a, b := mcp.NewInMemoryTransports()
				ss, err := server.Connect(ctx, a, nil)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { ss.Close() })
				cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, b, nil)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { cs.Close() })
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
				gotVolume, _ := fake.GetParam(1, "volume")
				gotPan, _ := fake.GetParam(1, "pan")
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
