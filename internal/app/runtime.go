package app

import (
	"context"
	"io"
	"log"
	"os"
	"path/filepath"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/winterstim/tonelab/internal/agent"
	"github.com/winterstim/tonelab/internal/config"
	"github.com/winterstim/tonelab/internal/daw"
	"github.com/winterstim/tonelab/internal/mcpserver"
	"github.com/winterstim/tonelab/internal/search"
	"github.com/winterstim/tonelab/internal/tracing"
	"github.com/winterstim/tonelab/internal/version"
)

// Runtime is everything above the DAW that an interface talks to, built
// once from the settings. The desktop window and the command line both
// stand on it, so neither has wiring of its own to drift.
type Runtime struct {
	Agent    *AgentService
	Settings *SettingsService
	DAW      daw.Client
	// Tools are for a host whose own model calls them: the same tools as
	// the chat's over the same DAW, chain cache and search, but a set of
	// their own, so a host's turns and the chat's do not end each other's.
	Tools         *agent.Tools
	release       func()
	shutdownTrace func(context.Context) error
}

// Assemble opens the DAW, builds the live and preview agents over one
// chain cache and one search provider, and the services above them.
func Assemble(settings config.Config, configPath string) (*Runtime, error) {
	return assemble(settings, configPath, os.Stdout)
}

// AssembleMCP reserves stdout for the MCP protocol.
func AssembleMCP(settings config.Config, configPath string) (*Runtime, error) {
	return assemble(settings, configPath, os.Stderr)
}

func assemble(settings config.Config, configPath string, traceOutput io.Writer) (*Runtime, error) {
	client, release, err := OpenDAW(settings)
	if err != nil {
		return nil, err
	}
	// A backend with a script of its own to put inside the DAW installs it
	// now, and says where, since the user has to point the DAW at it once.
	if installer, ok := client.(interface{ Install() (string, error) }); ok {
		if path, err := installer.Install(); err != nil {
			log.Printf("[tonelab] could not install the DAW script: %v", err)
		} else {
			log.Printf("[tonelab] DAW script at %s", path)
		}
	}

	shutdownTrace, err := tracing.Start(context.Background(), traceOutput)
	if err != nil {
		release()
		return nil, err
	}

	llm := agent.Config{BaseURL: settings.LLM.BaseURL, APIKey: settings.LLM.APIKey, Model: settings.LLM.Model, Prices: settings.Prices, Mode: settings.Agent.Mode}
	tools := agent.NewTools(client)
	live := agent.NewOrchestrator(llm, tools)
	// A separate agent whose changing tools are disarmed, so a preview
	// cannot reach the project even if something above it goes wrong.
	previewTools := agent.NewPreviewTools(client)
	previews := agent.NewOrchestrator(llm, previewTools)
	previews.ShareCosts(live)
	hostTools := agent.NewTools(client)

	// All look at the same project, so all read from one chain cache,
	// which remembers the last session's chains beside the conversations.
	dir := filepath.Dir(configPath)
	chains := agent.NewChainCache(NewChainStore(filepath.Join(dir, "chains.json"), settings.DAW.Backend))
	tools.ShareChains(chains)
	previewTools.ShareChains(chains)
	hostTools.ShareChains(chains)

	// Web search is optional and reads only, so every set shares it. A
	// bad search setting is logged, not fatal: the DAW works without it.
	applySearch := func(provider search.Provider) {
		tools.EnableSearch(provider)
		previewTools.EnableSearch(provider)
		hostTools.EnableSearch(provider)
	}
	if provider, err := search.New(settings.SearchConfig()); err != nil {
		log.Printf("[tonelab] search disabled: %v", err)
	} else {
		applySearch(provider)
	}

	return &Runtime{
		Agent:         BuildAgentService(live, previews, client, filepath.Join(dir, "conversations.json")),
		Settings:      NewSettingsService(configPath, live, previews, applySearch),
		DAW:           client,
		Tools:         hostTools,
		release:       release,
		shutdownTrace: shutdownTrace,
	}, nil
}

// MCPServer offers these tools to a host that brings its own model, the
// same tools the chat calls.
func (r *Runtime) MCPServer() *mcp.Server {
	return mcpserver.New(r.Tools, mcpserver.Options{
		Version: version.Version,
		Status: func() mcpserver.Status {
			status, err := r.Agent.GetDAWStatus()
			if err != nil {
				return mcpserver.Status{Detail: err.Error()}
			}
			return mcpserver.Status{Connected: status.Connected, Detail: status.Detail, VersionInfo: status.VersionInfo}
		},
	})
}

// Close lets the DAW backend unsubscribe and releases the transport.
func (r *Runtime) Close() {
	if r.shutdownTrace != nil {
		if err := r.shutdownTrace(context.Background()); err != nil {
			log.Printf("[tonelab] trace shutdown: %v", err)
		}
	}
	if closer, ok := r.DAW.(interface{ Close() error }); ok {
		if err := closer.Close(); err != nil {
			log.Printf("[tonelab] close DAW: %v", err)
		}
	}
	r.release()
}
