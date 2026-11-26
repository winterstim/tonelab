package main

import (
	"context"
	"embed"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/winterstim/tonelab/internal/app"
	"github.com/winterstim/tonelab/internal/config"
	"github.com/winterstim/tonelab/internal/mcpinstall"
	"github.com/winterstim/tonelab/internal/mcplocal"
	"github.com/winterstim/tonelab/internal/mcpstdio"
)

// Embedded so the app ships as one binary with no external asset path.

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	// Settings come from a file the user edits, so no DAW name, address or
	// endpoint is compiled in.
	configPath, err := config.Path()
	if err != nil {
		log.Fatal(err)
	}
	// A host started the app as its MCP server: no window, and stdout is
	// the host's, so nothing else runs.
	if len(os.Args) > 1 && os.Args[1] == "mcp" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		err := mcpstdio.Serve(ctx, configPath, "")
		cancelled := ctx.Err() != nil
		stop()
		if err != nil && !cancelled {
			log.Fatal(err)
		}
		return
	}
	settings, err := config.Load(configPath)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("[tonelab] %s", settings)

	// Everything above the DAW is assembled once, the same way the command
	// line assembles it, so the window is only a view on it.
	var desktop *application.App
	// An MCP server a host started may hold the DAW; it lets go for the
	// window, which then holds it and serves that host from here.
	dir := filepath.Dir(configPath)
	if err := mcplocal.Release(context.Background(), dir); err != nil {
		log.Printf("[tonelab] %v", err)
	}
	runtime, err := app.Assemble(settings, configPath)
	if err != nil {
		log.Fatal(err)
	}
	defer runtime.Close()
	if stop, err := mcplocal.Hold(runtime.MCPServer(), dir, nil); err != nil {
		log.Printf("[tonelab] MCP hosts cannot reach the DAW through the window: %v", err)
	} else {
		defer stop()
	}
	agentService, settingsService := runtime.Agent, runtime.Settings

	desktop = application.New(application.Options{
		Name:        "Tonelab",
		Description: "DAW companion with a natural-language, tool-calling agent layer",
		Services: []application.Service{
			application.NewService(agentService),
			application.NewService(settingsService),
			application.NewService(app.NewMCPService(executable(), mcpinstall.System())),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
	})

	desktop.Window.NewWithOptions(application.WebviewWindowOptions{
		Title: "Tonelab",
		// Window sized to the golden ratio (1000 / 618 ≈ 1.618).
		Width:  1000,
		Height: 618,
		// Below this the composer and the bar have nowhere left to go, and a
		// window that can be dragged into uselessness is a window that will
		// be.
		MinWidth:  420,
		MinHeight: 380,
		Mac: application.MacWindow{
			InvisibleTitleBarHeight: 50,
			Backdrop:                application.MacBackdropTranslucent,
			TitleBar:                application.MacTitleBarHiddenInset,
		},
		BackgroundColour: application.NewRGB(6, 7, 15),
		URL:              "/",
	})

	if err = desktop.Run(); err != nil {
		log.Print(err)
		runtime.Close()
		os.Exit(1) //nolint:gocritic // The runtime has already been closed on this exit path.
	}
}

// executable is the path a host is told to start. Nothing is registered
// when it cannot be read, which a host would only fail on later.
func executable() string {
	path, err := os.Executable()
	if err != nil {
		log.Printf("[tonelab] cannot tell hosts where the app is: %v", err)
	}
	return path
}
