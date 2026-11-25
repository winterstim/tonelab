package mcpserver_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/winterstim/tonelab/internal/agent"
	"github.com/winterstim/tonelab/internal/daw/dawtest"
	"github.com/winterstim/tonelab/internal/mcpserver"
	"github.com/winterstim/tonelab/internal/search"
)

type fakeSearch struct{ hits []search.Hit }

func (f fakeSearch) Search(ctx context.Context, query string, limit int) ([]search.Hit, error) {
	return f.hits, nil
}

// connect runs the server against a real client of the protocol, so what is
// tested is what a host sees on the wire, not this package's own types.
func connect(t *testing.T, tools *agent.Tools, opts mcpserver.Options) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	serverSide, clientSide := mcp.NewInMemoryTransports()
	server, err := mcpserver.New(tools, opts).Connect(ctx, serverSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })
	client, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, clientSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	return client
}

func callTool(t *testing.T, client *mcp.ClientSession, name string, args any) (agent.Result, bool) {
	t.Helper()
	result, err := client.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if len(result.Content) != 1 {
		t.Fatalf("%s: expected one content block, got %d", name, len(result.Content))
	}
	var decoded agent.Result
	if err := json.Unmarshal([]byte(result.Content[0].(*mcp.TextContent).Text), &decoded); err != nil {
		t.Fatalf("%s: result is not the agent's shape: %v", name, err)
	}
	return decoded, result.IsError
}

func TestHostIsOfferedFLTools(t *testing.T) {
	tools := agent.NewTools(dawtest.NewFake())
	tools.EnableSearch(fakeSearch{})
	client := connect(t, tools, mcpserver.Options{})
	listed, err := client.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	offered := map[string]*mcp.Tool{}
	for _, tool := range listed.Tools {
		offered[tool.Name] = tool
	}
	for _, name := range []string{"list_tracks", "get_param", "set_param", "list_fx", "list_plugin_params", "get_plugin_param", "set_plugin_param", "set_send_level", "get_send_level", "play", "stop", "undo"} {
		if offered[name] == nil {
			t.Errorf("missing %s", name)
		}
	}
	for _, name := range []string{"search", "fetch_page", "find_params", "get_fx_param", "set_fx_param"} {
		if offered[name] != nil {
			t.Errorf("unexpected %s", name)
		}
	}
	if !*offered["undo"].Annotations.DestructiveHint || offered["undo"].Annotations.IdempotentHint {
		t.Fatal("undo annotations")
	}
}

func TestPluginParametersByName(t *testing.T) {
	client := connect(t, agent.NewTools(dawtest.NewFake()), mcpserver.Options{})
	args := map[string]any{"track_id": 1, "fx_id": 1, "name": "Mix", "value": 0.4}
	result, failed := callTool(t, client, "set_plugin_param", args)
	if failed || !strings.Contains(fmt.Sprint(result.Value), "0.4") {
		t.Fatalf("set: %+v", result)
	}
	result, failed = callTool(t, client, "get_plugin_param", args)
	if failed || result.Value != 0.4 {
		t.Fatalf("get: %+v", result)
	}
}

func TestHandshakeCarriesTheAgentsRules(t *testing.T) {
	client := connect(t, agent.NewTools(dawtest.NewFake()), mcpserver.Options{Version: "v1.2.3"})
	init := client.InitializeResult()
	if init.Instructions != agent.Instructions {
		t.Fatal("the host's model must get the same rules as ours")
	}
	if init.ServerInfo.Version != "v1.2.3" {
		t.Fatalf("version %q", init.ServerInfo.Version)
	}
}

func TestSetParamReachesTheDAWAndReportsItsValue(t *testing.T) {
	backend := dawtest.NewFake()
	client := connect(t, agent.NewTools(backend), mcpserver.Options{})

	result, isError := callTool(t, client, "set_param", map[string]any{"track_id": 2, "param_name": "volume", "value": 0.25})
	if isError || result.Error != nil {
		t.Fatalf("unexpected failure: %+v", result.Error)
	}
	if got, _ := backend.GetParam(2, "volume"); got != 0.25 {
		t.Fatalf("the DAW holds %v", got)
	}
	if !strings.Contains(fmt.Sprint(result.Value), "0.25") {
		t.Fatalf("the host must be told what the DAW reports, got %v", result.Value)
	}
}

// A wrong call is a result the host's model reads and corrects, as ours
// does, not a protocol failure that ends the turn.
func TestDomainFailureIsAToolErrorWithItsCode(t *testing.T) {
	client := connect(t, agent.NewTools(dawtest.NewFake()), mcpserver.Options{})

	result, isError := callTool(t, client, "set_param", map[string]any{"track_id": 1, "param_name": "loudness", "value": 0.5})
	if !isError {
		t.Fatal("expected the call to be marked as an error")
	}
	if result.Error == nil || result.Error.Code == "" || !strings.Contains(result.Error.Message, "volume") {
		t.Fatalf("the refusal must carry a code and name what the DAW has: %+v", result.Error)
	}
}

func TestToolWithoutArgumentsRuns(t *testing.T) {
	backend := dawtest.NewFake()
	client := connect(t, agent.NewTools(backend), mcpserver.Options{})
	if _, isError := callTool(t, client, "undo", nil); isError {
		t.Fatal("undo takes no arguments and must run without any")
	}
	if backend.Undos() != 1 {
		t.Fatalf("undos %d", backend.Undos())
	}
}

func TestChangingCallsAreRateLimited(t *testing.T) {
	now := time.Unix(1000000, 0)
	client := connect(t, agent.NewTools(dawtest.NewFake()), mcpserver.Options{Now: func() time.Time { return now }, ChangesPerSecond: 1})
	if _, failed := callTool(t, client, "undo", nil); failed {
		t.Fatal("first call failed")
	}
	result, failed := callTool(t, client, "undo", nil)
	if !failed || result.Error.Code != "rate_limited" {
		t.Fatalf("expected rate limit: %+v", result)
	}
	now = now.Add(time.Second)
	if _, failed := callTool(t, client, "undo", nil); failed {
		t.Fatal("limit did not reset")
	}
}

func TestStatusIsOfferedWhenTheHostCanAsk(t *testing.T) {
	status := func() mcpserver.Status { return mcpserver.Status{Detail: "The DAW did not answer."} }
	client := connect(t, agent.NewTools(dawtest.NewFake()), mcpserver.Options{Status: status})

	result, isError := callTool(t, client, "daw_status", nil)
	if isError || !strings.Contains(fmt.Sprint(result.Value), "did not answer") {
		t.Fatalf("got %+v", result)
	}
	read, err := client.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: "tonelab://status"})
	if err != nil || !strings.Contains(read.Contents[0].Text, "did not answer") {
		t.Fatalf("status resource: %v %+v", err, read)
	}
}

func TestResourcesAnswerAsTheToolsDo(t *testing.T) {
	client := connect(t, agent.NewTools(dawtest.NewFake()), mcpserver.Options{})
	ctx := context.Background()

	tracks, err := client.ReadResource(ctx, &mcp.ReadResourceParams{URI: "tonelab://tracks"})
	if err != nil || !strings.Contains(tracks.Contents[0].Text, "Vocals") {
		t.Fatalf("tracks: %v %+v", err, tracks)
	}
	fx, err := client.ReadResource(ctx, &mcp.ReadResourceParams{URI: "tonelab://tracks/1/fx"})
	if err != nil || !strings.Contains(fx.Contents[0].Text, "Reverb") {
		t.Fatalf("fx: %v %+v", err, fx)
	}
	for _, uri := range []string{"tonelab://tracks/0/fx", "tonelab://tracks/x/fx"} {
		if _, err := client.ReadResource(ctx, &mcp.ReadResourceParams{URI: uri}); err == nil {
			t.Errorf("%s must not be found", uri)
		}
	}
}
