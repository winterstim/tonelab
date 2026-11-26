package mcpserver_test

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/winterstim/tonelab/internal/agent"
	"github.com/winterstim/tonelab/internal/codemode"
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
	ctx := t.Context()
	serverSide, clientSide := mcp.NewInMemoryTransports()
	server, err := mcpserver.New(tools, opts).Connect(ctx, serverSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := server.Close(); err != nil {
			t.Error(err)
		}
	})
	client, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, clientSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	})
	return client
}

func callTool(t *testing.T, client *mcp.ClientSession, name string, args any) (agent.Result, bool) {
	t.Helper()
	result, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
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
	listed, err := client.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	offered := map[string]*mcp.Tool{}
	for _, tool := range listed.Tools {
		offered[tool.Name] = tool
	}
	for _, name := range []string{"list_tracks", "get_param", "set_param", "list_fx", "list_plugin_params", "get_plugin_param", "set_plugin_param", "set_send_level", "get_send_level", "remove_send", "transport_state", "play", "stop", "undo", "run_script"} {
		if offered[name] == nil {
			t.Errorf("missing %s", name)
		}
	}
	for _, name := range []string{"search", "fetch_page", "find_params", "get_fx_param", "set_fx_param"} {
		if offered[name] != nil {
			t.Errorf("unexpected %s", name)
		}
	}
	references := regexp.MustCompile(`\b(?:list|get|set|find|fetch|remove)_[a-z_]+\b`)
	for _, tool := range listed.Tools {
		for _, name := range references.FindAllString(tool.Description, -1) {
			if offered[name] == nil {
				t.Errorf("%s description references unavailable tool %s", tool.Name, name)
			}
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
	if !strings.Contains(init.Instructions, "list_tracks") || strings.Contains(init.Instructions, "find_params") {
		t.Fatal("the host must receive instructions for its exposed tools")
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
	if got, fixtureErr := backend.GetParam(2, "volume"); fixtureErr != nil {
		t.Fatal(fixtureErr)
	} else if got != 0.25 {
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
	if result, isError := callTool(t, client, "undo", nil); !isError || result.Error.Code != "nothing_to_undo" {
		t.Fatalf("argument-free undo should report an empty journal: %+v", result)
	}
	if backend.Undos() != 0 {
		t.Fatal("undo must not touch the DAW history")
	}
}

func TestChangingCallsAreRateLimited(t *testing.T) {
	now := time.Unix(1000000, 0)
	client := connect(t, agent.NewTools(dawtest.NewFake()), mcpserver.Options{Now: func() time.Time { return now }, ChangesPerSecond: 1})
	if _, failed := callTool(t, client, "play", nil); failed {
		t.Fatal("first call failed")
	}
	result, failed := callTool(t, client, "play", nil)
	if !failed || result.Error.Code != "rate_limited" {
		t.Fatalf("expected rate limit: %+v", result)
	}
	now = now.Add(time.Second)
	if _, failed := callTool(t, client, "play", nil); failed {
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
	read, err := client.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "tonelab://status"})
	if err != nil || !strings.Contains(read.Contents[0].Text, "did not answer") {
		t.Fatalf("status resource: %v %+v", err, read)
	}
}

func TestResourcesAnswerAsTheToolsDo(t *testing.T) {
	client := connect(t, agent.NewTools(dawtest.NewFake()), mcpserver.Options{})
	ctx := t.Context()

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

func TestMCPAndScriptAPIDoNotDrift(t *testing.T) {
	fake := dawtest.NewFake()
	tools := agent.NewTools(fake)
	client := connect(t, tools, mcpserver.Options{
		Status: func() mcpserver.Status { return mcpserver.Status{Connected: true} },
	})

	listed, err := client.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	mcpMethods := map[string]bool{}
	for _, tool := range listed.Tools {
		if tool.Name == "run_script" || tool.Name == "daw_status" {
			continue
		}
		mcpMethods[codemode.MethodName(tool.Name)] = true
	}

	defs := agent.ToCodeModeDefs(tools.MCPDefinitions())
	decl := codemode.APIDeclaration(defs)

	// Inspect the actual runtime JS `daw` object methods generated from defs.
	res := codemode.Execute(t.Context(), defs, func(context.Context, string, json.RawMessage) codemode.ToolResult {
		return codemode.ToolResult{}
	}, nil, `return Object.keys(daw);`, codemode.Options{})
	if res.Error != nil {
		t.Fatalf("failed inspecting daw object: %+v", res.Error)
	}
	rawKeys, ok := res.Value.([]any)
	if !ok {
		t.Fatalf("expected []any keys, got %T", res.Value)
	}
	jsMethods := map[string]bool{}
	for _, k := range rawKeys {
		name, _ := k.(string)
		jsMethods[name] = true
	}

	for method := range mcpMethods {
		if !jsMethods[method] {
			t.Errorf("MCP tool method %q is missing from generated JS daw API", method)
		}
		if !strings.Contains(decl, method+"(") {
			t.Errorf("MCP tool method %q is missing from APIDeclaration:\n%s", method, decl)
		}
	}
	for method := range jsMethods {
		if !mcpMethods[method] {
			t.Errorf("generated JS daw method %q has no corresponding MCP tool", method)
		}
	}
}

func TestRunScriptAnnotationsAndRateLimit(t *testing.T) {
	now := time.Unix(1000000, 0)
	client := connect(t, agent.NewTools(dawtest.NewFake()), mcpserver.Options{
		Now:              func() time.Time { return now },
		ChangesPerSecond: 1,
	})

	listed, err := client.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var runScript *mcp.Tool
	for _, tool := range listed.Tools {
		if tool.Name == "run_script" {
			runScript = tool
			break
		}
	}
	if runScript == nil {
		t.Fatal("run_script not offered")
	}
	ann := runScript.Annotations
	if ann == nil || ann.ReadOnlyHint || ann.IdempotentHint || ann.DestructiveHint == nil || *ann.DestructiveHint || ann.OpenWorldHint == nil || *ann.OpenWorldHint {
		t.Fatalf("unexpected run_script annotations: %+v", ann)
	}

	if _, failed := callTool(t, client, "run_script", map[string]any{"script": "daw.listTracks();"}); failed {
		t.Fatal("first run_script failed")
	}
	res, failed := callTool(t, client, "run_script", map[string]any{"script": "daw.listTracks();"})
	if !failed || res.Error == nil || res.Error.Code != "rate_limited" {
		t.Fatalf("expected rate_limited on second run_script, got failed=%v res=%+v", failed, res)
	}
	now = now.Add(time.Second)
	if _, failed := callTool(t, client, "run_script", map[string]any{"script": "daw.listTracks();"}); failed {
		t.Fatal("rate limit did not reset after 1s")
	}
}

func TestRunScriptOverMCP(t *testing.T) {
	fake := dawtest.NewFake()
	client := connect(t, agent.NewTools(fake), mcpserver.Options{})

	script := `
		const tracks = daw.listTracks();
		daw.setParam(1, "volume", 0.35);
		daw.setSendLevel(1, 2, 0.5);
		return { count: tracks.length };
	`
	res, failed := callTool(t, client, "run_script", map[string]any{"script": script})
	if failed || res.Error != nil {
		t.Fatalf("run_script over MCP failed: %+v", res.Error)
	}
	snap := fake.Snapshot()
	if snap["Guitar/volume"] != 0.35 || snap["Guitar/send:Vocals"] != 0.5 {
		t.Fatalf("unexpected DAW snapshot after run_script: %+v", snap)
	}

	// Single undo reverts both changes made by the script.
	if _, failed := callTool(t, client, "undo", nil); failed {
		t.Fatal("undo failed")
	}
	reverted := fake.Snapshot()
	if reverted["Guitar/volume"] != 0.75 || reverted["Guitar/send:Vocals"] != 0.0 {
		t.Fatalf("single undo did not revert script changes: %+v", reverted)
	}
}

func TestMCPAndCodeModePreserveUnitsRemoveSendTransportAndJournal(t *testing.T) {
	fake := dawtest.NewFake()
	client := connect(t, agent.NewTools(fake), mcpserver.Options{})

	// MCP: unknown track rejected
	res, failed := callTool(t, client, "set_param", map[string]any{"track_id": 99, "param_name": "volume", "value": 0.5})
	if !failed || res.Error == nil || res.Error.Code != "unknown_track" {
		t.Fatalf("expected unknown_track, got failed=%v res=%+v", failed, res)
	}

	// MCP: dB volume & signed percent pan
	res, failed = callTool(t, client, "set_param", map[string]any{"track_id": 1, "param_name": "volume", "db": -6.0})
	if failed || !strings.Contains(fmt.Sprint(res.Value), "read_back") {
		t.Fatalf("set_param db failed: %+v", res)
	}
	res, failed = callTool(t, client, "set_param", map[string]any{"track_id": 1, "param_name": "pan", "percent": -50.0})
	if failed {
		t.Fatalf("set_param percent failed: %+v", res.Error)
	}
	if got, fixtureErr := fake.GetParam(1, "pan"); fixtureErr != nil {
		t.Fatal(fixtureErr)
	} else if got != 0.25 {
		t.Fatalf("expected pan 0.25 for -50%%, got %v", got)
	}

	// MCP: transport_state + play/stop confirmation
	res, failed = callTool(t, client, "play", nil)
	if failed || !strings.Contains(fmt.Sprint(res.Value), "confirmed:true") {
		t.Fatalf("play failed: %+v", res)
	}
	res, failed = callTool(t, client, "transport_state", nil)
	if failed || !strings.Contains(fmt.Sprint(res.Value), "playing:true") {
		t.Fatalf("transport_state failed: %+v", res)
	}
	res, failed = callTool(t, client, "stop", nil)
	if failed || !strings.Contains(fmt.Sprint(res.Value), "confirmed:true") {
		t.Fatalf("stop failed: %+v", res)
	}

	// Code Mode: db, percent, removeSend, setPluginParam, transportState in one script + single undo
	script := `
		daw.setParam({ track_id: 2, param_name: "volume", db: -6 });
		daw.setParam({ track_id: 2, param_name: "pan", percent: 50 });
		daw.setPluginParam(1, 1, "Mix", 0.2);
		daw.setSendLevel({ track_id: 1, destination: 2, db: -6 });
		const stateBeforeRemove = daw.getSendLevel(1, 2);
		daw.removeSend(1, 2);
		const stateAfterRemove = daw.getSendLevel(1, 2);
		const tr = daw.transportState();
		return { routedBefore: stateBeforeRemove.routed, routedAfter: stateAfterRemove.routed, playing: tr.playing };
	`
	res, failed = callTool(t, client, "run_script", map[string]any{"script": script})
	if failed || res.Error != nil {
		t.Fatalf("run_script failed: %+v", res.Error)
	}
	snap := fake.Snapshot()
	if snap["Vocals/pan"] != 0.75 || snap["Guitar/fx:Reverb:Mix"] != 0.2 || snap["Guitar/send:Vocals"] != 0.0 {
		t.Fatalf("unexpected snapshot after run_script: %+v", snap)
	}
	outBytes, fixtureErr := json.Marshal(res.Value)
	if fixtureErr != nil {
		t.Fatal(fixtureErr)
	}
	if !strings.Contains(string(outBytes), `"routedBefore":true`) || !strings.Contains(string(outBytes), `"routedAfter":false`) {
		t.Fatalf("unexpected script return value: %s", outBytes)
	}

	// Single undo reverts all writes made by the script (including WriteFX and Vocals pan/volume).
	if _, failed := callTool(t, client, "undo", nil); failed {
		t.Fatal("undo after run_script failed")
	}
	reverted := fake.Snapshot()
	if reverted["Vocals/volume"] != 0.75 || reverted["Vocals/pan"] != 0.5 || reverted["Guitar/fx:Reverb:Mix"] != 0.5 {
		t.Fatalf("single undo did not revert all script writes: %+v", reverted)
	}
}
