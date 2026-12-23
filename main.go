package main

import (
	"fmt"
	"os"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/vindhyadatascience/vmup/internal/cli"
	"github.com/vindhyadatascience/vmup/internal/core"
	"github.com/vindhyadatascience/vmup/internal/selfupdate"
	"github.com/vindhyadatascience/vmup/internal/tui"
)

// version is the build version, injected at release time via -ldflags
// "-X main.version=...". It defaults to "dev" for local builds.
var version = "dev"

func main() {
	if len(os.Args) > 1 {
		if len(os.Args) > 2 && os.Args[1] == "help" && os.Args[2] == "mcp" {
			os.Exit(runMCP([]string{"--help"}, os.Stdout, os.Stderr))
		}
		if len(os.Args) > 2 && os.Args[1] == "help" && os.Args[2] == "update" {
			os.Exit(runUpdate([]string{"--help"}))
		}
		switch os.Args[1] {
		case "mcp":
			os.Exit(runMCP(os.Args[2:], os.Stdout, os.Stderr))
		case "update":
			// Not a command of internal/cli: those want gcloud, and someone whose
			// gcloud is broken should still be able to upgrade.
			os.Exit(runUpdate(os.Args[2:]))
		case "--version", "-v", "version":
			fmt.Printf("vmup %s\n", version)
			return
		default:
			os.Exit(cli.Main(os.Args[1:]))
		}
	}

	// Remove a binary displaced by a previous update. No-op except on Windows,
	// where the old file could not be deleted while the updating process was
	// still running.
	selfupdate.SweepLeftovers()

	c := core.New("tui")
	if err := c.CheckGCloud(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	// Share the build version with the TUI so the title bar matches --version.
	tui.Version = version

	app := tui.NewApp(c)

	p := tea.NewProgram(app, tea.WithAltScreen())
	app.SetProgram(p)

	_, err := p.Run()

	// Covers every exit path, including `q`, which bubbletea handles before
	// Update sees the QuitMsg. Called explicitly rather than deferred so the
	// os.Exit below cannot skip it.
	app.Cleanup()

	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}
