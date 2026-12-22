package main

import (
	"fmt"
	"os"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/vindhyadatascience/vmup/internal/core"
	"github.com/vindhyadatascience/vmup/internal/tui"
)

// version is the build version, injected at release time via -ldflags
// "-X main.version=...". It defaults to "dev" for local builds.
var version = "dev"

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "mcp":
			os.Exit(runMCP(os.Args[2:], os.Stdout, os.Stderr))
		case "--version", "-v", "version":
			fmt.Printf("vmup %s\n", version)
			return
		case "--help", "-h", "help":
			fmt.Println("vmup — a TUI for launching and managing GCP compute instances")
			fmt.Println("\nUsage:")
			fmt.Println("  vmup            Launch the interactive TUI")
			fmt.Println("  vmup mcp        Serve AI assistants over MCP (see 'vmup mcp --help')")
			fmt.Println("  vmup --version  Print the version and exit")
			return
		}
	}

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
