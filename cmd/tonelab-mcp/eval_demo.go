package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/winterstim/tonelab/internal/agent"
	"github.com/winterstim/tonelab/internal/daw/dawtest"
	"github.com/winterstim/tonelab/internal/evalfixture"
	"github.com/winterstim/tonelab/internal/mcpserver"
)

func serveEvalDemo(ctx context.Context, fixture, output string, scripts, readOnly bool) error {
	fake := dawtest.NewFake()
	if fixture != "" {
		var err error
		fake, err = evalfixture.LoadFile(fixture)
		if err != nil {
			return err
		}
	}
	var mu sync.Mutex
	state := evalfixture.DemoState{Initial: fake.Snapshot()}
	save := func() error {
		if output == "" {
			return nil
		}
		state.Session, state.Transport.Playing = fake.Export()
		state.Final = fake.Snapshot()
		return writeDemoState(output, state)
	}
	toolset := agent.NewTools(fake)
	journal := new(agent.UndoSession)
	if err := restoreDemo(ctx, output, readOnly, fake, toolset, journal, &state); err != nil {
		return err
	}

	if err := save(); err != nil {
		return err
	}
	server := mcpserver.New(toolset, mcpserver.Options{DemoJournal: journal, ReadOnly: readOnly, DisableScripts: !scripts, Observe: func(step agent.Step, result agent.Result) error {
		mu.Lock()
		defer mu.Unlock()
		state.Calls = append(state.Calls, evalfixture.DemoCall{Step: step, Result: result})
		return save()
	}})
	err := server.Run(ctx, &mcp.StdioTransport{})
	mu.Lock()
	defer mu.Unlock()
	return errors.Join(err, save())
}

func writeDemoState(output string, state evalfixture.DemoState) error {
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(output), ".tonelab-state-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name()) //nolint:errcheck // Renaming the temporary file removes its original path.
	_, writeErr := file.Write(data)
	if err = errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), output)
}

func restoreDemo(ctx context.Context, output string, readOnly bool, fake *dawtest.Fake, tools *agent.Tools, journal *agent.UndoSession, state *evalfixture.DemoState) error {
	if output == "" {
		return nil
	}
	data, err := os.ReadFile(output) // #nosec G304 -- The explicit demo output path belongs to the local caller.
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if readOnly {
		return errors.New("read-only demo requires a new state file")
	}
	var prior evalfixture.DemoState
	if err := json.Unmarshal(data, &prior); err != nil {
		return err
	}
	if !reflect.DeepEqual(prior.Initial, state.Initial) {
		return errors.New("saved demo state uses a different fixture")
	}
	window := mcpserver.UndoWindow{Journal: journal}
	for _, call := range prior.Calls {
		if err := replayDemoCall(ctx, tools, &window, call); err != nil {
			return err
		}
	}
	if !reflect.DeepEqual(prior.Final, fake.Snapshot()) {
		return errors.New("replayed demo did not reproduce the saved state")
	}
	state.Calls = prior.Calls
	return nil
}

func replayDemoCall(ctx context.Context, tools *agent.Tools, window *mcpserver.UndoWindow, call evalfixture.DemoCall) error {
	if call.Step.Failed && call.Result.Error != nil && call.Result.Error.Code == "rate_limited" {
		return nil
	}
	args := json.RawMessage(call.Step.Arguments)
	invoke := tools.CallMCP
	if call.Step.Tool == "run_script" {
		invoke = tools.CallContext
	}
	var replay agent.Result
	if call.Step.MCPCallTime == nil {
		replay = invoke(window.Journal.Context(ctx), call.Step.Tool, args)
	} else {
		replay = window.Call(ctx, *call.Step.MCPCallTime, call.Step.MCPScriptID, call.Step.Tool, args, invoke)
	}
	if (replay.Error != nil) != call.Step.Failed {
		return fmt.Errorf("could not replay demo call %s", call.Step.Tool)
	}
	return nil
}
