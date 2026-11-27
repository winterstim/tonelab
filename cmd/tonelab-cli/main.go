// Command tonelab-cli is Tonelab in a terminal: the same backend the
// desktop window stands on, with a prompt instead of a window. One-shot
// for scripts, interactive otherwise.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
	"golang.org/x/term"

	"github.com/winterstim/tonelab/internal/app"
	"github.com/winterstim/tonelab/internal/config"
	"github.com/winterstim/tonelab/internal/mcplocal"
)

func main() {
	os.Exit(runCLI())
}

func runCLI() int {
	demo := flag.Bool("demo", false, "use a simulated DAW session")
	dawName := flag.String("daw", "", "use this DAW backend for this run instead of the configured one")
	preview := flag.Bool("preview", false, "show the plan instead of applying a one-shot command")
	asJSON := flag.Bool("json", false, "print the one-shot result as JSON")
	quiet := flag.Bool("quiet", false, "suppress the backend log")
	flag.Usage = usage
	flag.Parse()

	if *quiet || !*asJSON && flag.NArg() == 0 {
		// The backend logs tool traffic to stderr, which would
		// scribble over an interactive screen.
		log.SetOutput(io.Discard)
	}

	if *demo {
		*dawName = "demo"
	}
	configPath, err := config.Path()
	if err != nil {
		return reportError(err)
	}
	if flag.Arg(0) == "mcp" {
		// Before the settings are read and the terminal is asked anything:
		// stdout belongs to the host from here on.
		runMCP(configPath, *dawName, flag.Args()[1:])
		return 0
	}
	settings, err := loadCLISettings(configPath, *demo)
	if err != nil {
		return reportError(err)
	}
	// Asked now, while stdin is still ours: once the prompt owns it the
	// terminal's answer would be read as keystrokes and the background
	// would default to dark, which paints a light terminal unreadable.
	detectedDark = lipgloss.HasDarkBackground()
	loadTheme(configPath)
	if *dawName != "" {
		settings.DAW.Backend = *dawName
	}
	if !isTerminal() || os.Getenv("NO_COLOR") != "" {
		// Piped or asked for plain: no colour codes in what a script reads.
		lipgloss.SetColorProfile(termenv.Ascii)
		plain = true
	}
	// An MCP server a host started may hold the DAW; it lets go for a
	// person at the terminal.
	dir := filepath.Dir(configPath)
	if err := func() error {
		if *demo {
			return nil
		}
		return mcplocal.Release(context.Background(), dir)
	}(); err != nil {
		return reportError(err)
	}
	runtime, err := app.Assemble(settings, configPath)
	if err != nil {
		return reportError(err)
	}
	defer runtime.Close()

	if flag.NArg() == 0 {
		return runInteractive(runtime, settings, configPath, *demo)
	}
	return runOneShot(runtime, flag.Args(), *preview, *asJSON)
}

func loadCLISettings(configPath string, demo bool) (config.Config, error) {
	settings, err := config.Load(configPath)
	if demo {
		var first *config.FirstRunError
		if errors.As(err, &first) {
			settings, _, err = config.LoadOrTemplate(configPath)
		}
	}
	return settings, err
}

func runInteractive(runtime *app.Runtime, settings config.Config, configPath string, demo bool) int {
	if !isTerminal() {
		return reportError(errors.New("interactive mode needs a terminal; pass the command as arguments"))
	}
	if !demo {
		if stop, err := mcplocal.Hold(runtime.MCPServer(), filepath.Dir(configPath), nil); err == nil {
			defer stop()
		}
	}
	program := tea.NewProgram(newModel(runtime, settings, configPath))
	if _, err := program.Run(); err != nil {
		return reportError(err)
	}
	return 0
}

func runOneShot(runtime *app.Runtime, args []string, preview, asJSON bool) int {
	if args[0] == "status" {
		status, err := runtime.Agent.GetDAWStatus()
		if err != nil {
			return reportError(err)
		}
		if err := emit(asJSON, status, func() string { return renderStatus(status) }); err != nil {
			return reportError(err)
		}
		return 0
	}
	response, err := oneShotTurn(runtime.Agent, args, preview)
	if err != nil {
		return reportError(err)
	}
	if err := emit(asJSON, response, func() string { return renderResponse(response) }); err != nil {
		return reportError(err)
	}
	if args[0] == "undo" {
		return 0
	}
	return exitCode(response)
}

func oneShotTurn(agent *app.AgentService, args []string, preview bool) (app.AgentResponse, error) {
	if args[0] == "undo" {
		return agent.Undo()
	}
	text := strings.Join(args, " ")
	if preview {
		return agent.PreviewCommand(text)
	}
	return agent.SendCommand(text)
}

// exitCode is what a script can branch on: 1 when the turn failed, 2 when
// it ran but the DAW did not confirm a change, which is a different
// question from whether the command was understood.
func exitCode(response app.AgentResponse) int {
	if response.Error != nil {
		return 1
	}
	for _, change := range response.Changed {
		if change.NewValue == nil {
			return 2
		}
	}
	return 0
}

func isTerminal() bool { return term.IsTerminal(int(os.Stdout.Fd())) }

func emit(asJSON bool, value any, render func() string) error {
	if asJSON {
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		return encoder.Encode(value)
	}
	_, err := fmt.Println(render())
	return err
}

func fail(err error) {
	os.Exit(reportError(err))
}

func reportError(err error) int {
	fmt.Fprintln(os.Stderr, theme.Error.Render(err.Error()))
	return 1
}

func usage() {
	fmt.Fprintln(os.Stderr, gradient("tonelab-cli"))
	fmt.Fprintln(os.Stderr, `
  tonelab-cli                         talk to the DAW interactively
  tonelab-cli <command in words>      run one command and exit
  tonelab-cli --preview <command>     show what it would do, change nothing
  tonelab-cli status                  is the DAW answering
  tonelab-cli undo                    ask the DAW to take back its last change
  tonelab-cli mcp                     serve the DAW tools to Claude, Codex or another MCP host
  tonelab-cli mcp install [host...]   add Tonelab to the hosts on this machine; remove takes it out

  --demo         use a simulated DAW session
  --daw <name>   use another DAW backend for this run
  --json         machine-readable output for one-shot commands
  --quiet        hide the backend log

  /settings in the interactive prompt sets the model endpoint, model and API key.
  /theme in the interactive prompt picks the look: fire, lagoon, emerald, white, black, adaptive; add light or dark for the background.

Settings come from the same config file the desktop app uses; TONELAB_CONFIG
points at another one.`)
}
