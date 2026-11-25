// Package mcpserver offers the agent's tools over the Model Context
// Protocol, to a host whose own model calls them: Claude Desktop, Claude
// Code, Codex, Cursor. The tools are the agent's own, not a second set, so
// Tonelab's chat and a host can never be offered different ones. No model
// and no key of ours is involved: the host brings the model.
package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/winterstim/tonelab/internal/agent"
	"github.com/winterstim/tonelab/internal/daw"
)

// turnGap is how long a host must be quiet for its next call to start a new
// turn. The agent reads a page only if a search in the same turn returned
// it; a host has no turns of its own, but its model searches and reads in
// one burst, and a person thinking between requests is well past a minute.
const turnGap = time.Minute

// Status is whether the DAW is answering, and why not when it is not.
type Status struct {
	Connected bool   `json:"connected"`
	Detail    string `json:"detail"`
}

// Options are what the host process knows and this package does not.
type Options struct {
	// Version is the build's, reported to the host in the handshake.
	Version string
	// Status asks the DAW whether it is there. Nil leaves daw_status out.
	Status func() Status
	// ChangesPerSecond limits changing calls; zero defaults to 10.
	ChangesPerSecond int
	// Now stands in for the clock in tests.
	Now func() time.Time
}

type server struct {
	tools  *agent.Tools
	status func() Status
	now    func() time.Time

	// mu makes calls one at a time, as the agent's own loop makes them: a
	// host may send several at once, and two sets racing on one fader
	// leave whichever the DAW happened to take last.
	mu      sync.Mutex
	last    time.Time
	changes []time.Time
	limit   int
}

// New builds the server over one set of tools. Tools are listed once, from
// what the DAW offered at the time, which is when the host asks.
func New(tools *agent.Tools, opts Options) *mcp.Server {
	s := &server{tools: tools, status: opts.Status, now: opts.Now}
	s.limit = opts.ChangesPerSecond
	if s.limit <= 0 {
		s.limit = 10
	}
	if s.now == nil {
		s.now = time.Now
	}
	version := opts.Version
	if version == "" {
		version = "dev"
	}
	srv := mcp.NewServer(&mcp.Implementation{Name: "tonelab", Title: "Tonelab", Version: version}, &mcp.ServerOptions{
		Instructions: agent.Instructions,
		// Without this the SDK announces logging, which nothing here sends.
		Capabilities: &mcp.ServerCapabilities{},
	})

	offered := map[string]bool{}
	for _, definition := range tools.Definitions() {
		if definition.Web || definition.Name == "find_params" || definition.Name == "get_fx_param" || definition.Name == "set_fx_param" {
			continue
		}
		offered[definition.Name] = true
		srv.AddTool(toolOf(definition), s.call(definition.Name))
	}
	for _, name := range []string{"play", "stop"} {
		name := name
		srv.AddTool(&mcp.Tool{Name: name, Description: "Ask FL Studio to " + name + ".", InputSchema: map[string]any{"type": "object", "properties": map[string]any{}}, Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(false), IdempotentHint: true, OpenWorldHint: ptr(false)}}, s.call(name))
	}
	srv.AddTool(&mcp.Tool{Name: "set_send_level", Description: "Set the send level to a destination mixer track, normalized from 0 to 1.", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"track_id": map[string]any{"type": "integer", "minimum": 1}, "destination": map[string]any{"type": "integer", "minimum": 1}, "value": map[string]any{"type": "number", "minimum": 0, "maximum": 1}}, "required": []string{"track_id", "destination", "value"}}, Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(false), IdempotentHint: true, OpenWorldHint: ptr(false)}}, s.call("set_send_level"))
	for _, name := range []string{"list_plugin_params", "get_plugin_param", "set_plugin_param"} {
		props := map[string]any{"track_id": map[string]any{"type": "integer", "minimum": 1}, "fx_id": map[string]any{"type": "integer", "minimum": 1}}
		required := []string{"track_id", "fx_id"}
		if name != "list_plugin_params" {
			props["name"] = map[string]any{"type": "string", "minLength": 1}
			required = append(required, "name")
		}
		if name == "set_plugin_param" {
			props["value"] = map[string]any{"type": "number", "minimum": 0, "maximum": 1}
			required = append(required, "value")
		}
		change := name == "set_plugin_param"
		srv.AddTool(&mcp.Tool{Name: name, Description: "List or access an FL Studio plugin's parameters by name.", InputSchema: map[string]any{"type": "object", "properties": props, "required": required}, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: !change, DestructiveHint: ptr(false), IdempotentHint: change, OpenWorldHint: ptr(false)}}, s.call(name))
	}
	if s.status != nil {
		srv.AddTool(&mcp.Tool{
			Name:        "daw_status",
			Description: "Whether the DAW is answering, and what to check when it is not.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
			Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)},
		}, s.callStatus)
		srv.AddResource(&mcp.Resource{
			URI: "tonelab://status", Name: "status", MIMEType: "application/json",
			Description: "Whether the DAW is answering.",
		}, s.readStatus)
	}
	if offered["list_tracks"] {
		srv.AddResource(&mcp.Resource{
			URI: "tonelab://tracks", Name: "tracks", MIMEType: "application/json",
			Description: "The project's tracks by number and name.",
		}, s.readTool("list_tracks", func(string) json.RawMessage { return json.RawMessage(`{}`) }))
	}
	if offered["list_fx"] {
		srv.AddResourceTemplate(&mcp.ResourceTemplate{
			URITemplate: "tonelab://tracks/{track}/fx", Name: "fx", MIMEType: "application/json",
			Description: "The effects on one track, by number and name.",
		}, s.readTool("list_fx", trackArguments))
	}
	return srv
}

// toolOf states the agent's own account of a tool in the protocol's terms.
// A set is not marked destructive: it replaces a value the DAW's own undo
// brings back, where undo itself takes back whatever the DAW did last.
func toolOf(definition agent.Tool) *mcp.Tool {
	annotations := &mcp.ToolAnnotations{OpenWorldHint: ptr(definition.Web)}
	switch definition.Effect {
	case agent.Reads:
		annotations.ReadOnlyHint = true
	case agent.Changes:
		annotations.DestructiveHint = ptr(false)
		annotations.IdempotentHint = true
	case agent.Reverts:
		annotations.DestructiveHint = ptr(true)
	}
	schema := definition.InputSchema
	if definition.Name == "get_param" || definition.Name == "set_param" {
		schema = map[string]any{"type": "object", "properties": map[string]any{"track_id": map[string]any{"type": "integer", "minimum": 1}, "param_name": map[string]any{"type": "string", "enum": []string{"volume", "pan", "mute", "solo"}}}, "required": []string{"track_id", "param_name"}}
		if definition.Name == "set_param" {
			schema["properties"].(map[string]any)["value"] = map[string]any{"type": []string{"number", "boolean"}, "minimum": 0, "maximum": 1}
			schema["required"] = []string{"track_id", "param_name", "value"}
		}
	}
	return &mcp.Tool{
		Name:        definition.Name,
		Description: definition.Description,
		InputSchema: schema,
		Annotations: annotations,
	}
}

// call runs one tool as the agent's loop would, and hands back exactly what
// the agent's own model is shown, so the two cannot be told different things.
// A domain failure is a result the model reads and retries from, not a
// protocol error.
func (s *server) call(name string) mcp.ToolHandler {
	return func(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		result := s.runLimited(ctx, name, request.Params.Arguments)
		status := "ok"
		if result.Error != nil {
			status = result.Error.Code
		}
		log.Printf("[mcp] tool=%s status=%s (model usage unavailable from host)", name, status)
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: encode(result)}},
			IsError: result.Error != nil,
		}, nil
	}
}

func (s *server) runLimited(ctx context.Context, name string, args json.RawMessage) agent.Result {
	s.mu.Lock()
	defer s.mu.Unlock()
	changing := name == "set_param" || name == "set_fx_param" || name == "undo" || name == "play" || name == "stop" || name == "set_send_level" || name == "set_plugin_param"
	if changing {
		now := s.now()
		recent := s.changes[:0]
		for _, at := range s.changes {
			if now.Sub(at) < time.Second {
				recent = append(recent, at)
			}
		}
		s.changes = recent
		if len(recent) >= s.limit {
			return agent.Result{Error: &agent.Error{Code: "rate_limited", Message: "Too many changing calls; try again after one second."}}
		}
		s.changes = append(s.changes, now)
	}
	return s.runLocked(ctx, name, args)
}

func (s *server) run(name string, args json.RawMessage) agent.Result {
	return s.runContext(context.Background(), name, args)
}

func (s *server) runContext(ctx context.Context, name string, args json.RawMessage) agent.Result {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.runLocked(ctx, name, args)
}

func (s *server) runLocked(ctx context.Context, name string, args json.RawMessage) agent.Result {
	now := s.now()
	if s.last.IsZero() || now.Sub(s.last) >= turnGap {
		s.tools.BeginTurn()
	}
	s.last = now
	if len(args) == 0 {
		args = json.RawMessage(`{}`)
	}
	if name == "get_param" || name == "set_param" {
		var v struct {
			Track int    `json:"track_id"`
			Name  string `json:"param_name"`
			Value any    `json:"value"`
		}
		if json.Unmarshal(args, &v) != nil || v.Track < 1 || (v.Name != "volume" && v.Name != "pan" && v.Name != "mute" && v.Name != "solo") {
			return agent.Result{Error: &agent.Error{Code: "invalid_arguments", Message: "A positive track_id and volume, pan, mute or solo parameter are required."}}
		}
		if name == "set_param" {
			switch v.Name {
			case "volume", "pan":
				value, ok := v.Value.(float64)
				if !ok || value < 0 || value > 1 {
					return agent.Result{Error: &agent.Error{Code: "invalid_arguments", Message: "Value must be a number from 0 to 1."}}
				}
			default:
				if _, ok := v.Value.(bool); !ok {
					return agent.Result{Error: &agent.Error{Code: "invalid_arguments", Message: "Value must be a boolean."}}
				}
			}
		}
	}
	if name == "list_plugin_params" || name == "get_plugin_param" || name == "set_plugin_param" {
		var v struct {
			Track int      `json:"track_id"`
			FX    int      `json:"fx_id"`
			Name  string   `json:"name"`
			Value *float64 `json:"value"`
		}
		if json.Unmarshal(args, &v) != nil || v.Track < 1 || v.FX < 1 || (name != "list_plugin_params" && strings.TrimSpace(v.Name) == "") || (name == "set_plugin_param" && (v.Value == nil || *v.Value < 0 || *v.Value > 1)) {
			return agent.Result{Error: &agent.Error{Code: "invalid_arguments", Message: "Invalid track, plugin, parameter name or value."}}
		}
		source, ok := s.tools.Client().(interface {
			FXChain(int, time.Duration) ([]daw.FX, error)
			ReadFXParam(int, int, int, time.Duration) (float64, error)
			SetFXParam(int, int, int, float64) error
			ConfirmFXParam(int, int, int, time.Duration) (float64, error)
		})
		if !ok {
			return agent.Result{Error: &agent.Error{Code: "not_supported", Message: "Plugin access is unavailable."}}
		}
		chain, err := source.FXChain(v.Track, 3*time.Second)
		if err != nil {
			return agent.Result{Error: &agent.Error{Code: "daw_command_failed", Message: err.Error()}}
		}
		var plugin *daw.FX
		for i := range chain {
			if chain[i].Number == v.FX {
				plugin = &chain[i]
				break
			}
		}
		if plugin == nil {
			return agent.Result{Error: &agent.Error{Code: "unknown_plugin", Message: "Plugin not found."}}
		}
		if name == "list_plugin_params" {
			return agent.Result{Value: plugin.Params}
		}
		var param *daw.FXParam
		for i := range plugin.Params {
			if plugin.Params[i].Name == v.Name {
				if param != nil {
					return agent.Result{Error: &agent.Error{Code: "ambiguous_parameter", Message: "More than one parameter has that name."}}
				}
				param = &plugin.Params[i]
			}
		}
		if param == nil {
			return agent.Result{Error: &agent.Error{Code: "unknown_parameter", Message: "Parameter not found."}}
		}
		if name == "get_plugin_param" {
			value, err := source.ReadFXParam(v.Track, v.FX, param.Number, 2*time.Second)
			if err != nil {
				return agent.Result{Error: &agent.Error{Code: "value_unknown", Message: err.Error()}}
			}
			return agent.Result{Value: value}
		}
		if err := source.SetFXParam(v.Track, v.FX, param.Number, *v.Value); err != nil {
			return agent.Result{Error: &agent.Error{Code: "daw_command_failed", Message: err.Error()}}
		}
		confirmed, err := source.ConfirmFXParam(v.Track, v.FX, param.Number, 700*time.Millisecond)
		if err != nil {
			return agent.Result{Value: map[string]any{"requested": *v.Value, "confirmed": "unverified"}}
		}
		return agent.Result{Value: map[string]any{"requested": *v.Value, "confirmed": confirmed}}
	}
	if name == "play" || name == "stop" {
		var err error
		if name == "play" {
			err = s.tools.Client().Play()
		} else {
			err = s.tools.Client().Stop()
		}
		if err != nil {
			return agent.Result{Error: &agent.Error{Code: "daw_command_failed", Message: err.Error()}}
		}
		return agent.Result{Value: map[string]any{"requested": name, "confirmed": "unverified"}}
	}
	if name == "set_send_level" {
		var v struct {
			Track       int      `json:"track_id"`
			Destination int      `json:"destination"`
			Value       *float64 `json:"value"`
		}
		if json.Unmarshal(args, &v) != nil || v.Track < 1 || v.Destination < 1 || v.Value == nil || *v.Value < 0 || *v.Value > 1 {
			return agent.Result{Error: &agent.Error{Code: "invalid_arguments", Message: "track_id and destination must be positive integers and value must be between 0 and 1."}}
		}
		if err := s.tools.Client().SetTrackSendVolume(v.Track, v.Destination, *v.Value); err != nil {
			return agent.Result{Error: &agent.Error{Code: "daw_command_failed", Message: err.Error()}}
		}
		return agent.Result{Value: map[string]any{"requested": *v.Value, "confirmed": "unverified"}}
	}
	if name == "undo" {
		result := s.tools.CallContext(ctx, name, args)
		if result.Error == nil {
			result.Value = map[string]any{"requested": "undo", "confirmed": "unverified"}
		}
		return result
	}
	return s.tools.CallContext(ctx, name, args)
}

func (s *server) callStatus(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	body, _ := json.Marshal(agent.Result{Value: s.status()})
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}, nil
}

func (s *server) readStatus(ctx context.Context, request *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
	body, _ := json.Marshal(s.status())
	return contents(request.Params.URI, string(body)), nil
}

// readTool serves a resource from the tool that answers the same question,
// so reading it and calling the tool cannot disagree.
func (s *server) readTool(name string, arguments func(uri string) json.RawMessage) mcp.ResourceHandler {
	return func(ctx context.Context, request *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		uri := request.Params.URI
		args := arguments(uri)
		if args == nil {
			return nil, mcp.ResourceNotFoundError(uri)
		}
		result := s.run(name, args)
		if result.Error != nil {
			return nil, fmt.Errorf("%s: %s", result.Error.Code, result.Error.Message)
		}
		body, err := json.Marshal(result.Value)
		if err != nil {
			return nil, err
		}
		return contents(uri, string(body)), nil
	}
}

// trackArguments reads the track out of tonelab://tracks/{track}/fx; nil
// for anything else, which is then not found rather than guessed at.
func trackArguments(uri string) json.RawMessage {
	rest, ok := strings.CutPrefix(uri, "tonelab://tracks/")
	if !ok {
		return nil
	}
	number, ok := strings.CutSuffix(rest, "/fx")
	if !ok {
		return nil
	}
	n, err := strconv.Atoi(number)
	if err != nil || n < 1 {
		return nil
	}
	return json.RawMessage(fmt.Sprintf(`{"track_id": %d}`, n))
}

func contents(uri, text string) *mcp.ReadResourceResult {
	return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: uri, MIMEType: "application/json", Text: text}}}
}

func encode(result agent.Result) string {
	body, err := json.Marshal(result)
	if err != nil {
		return `{"error":{"code":"internal","message":"the tool result could not be encoded"}}`
	}
	return string(body)
}

func ptr[T any](v T) *T { return &v }
