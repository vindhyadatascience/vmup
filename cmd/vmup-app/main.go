//go:build !linux || desktop || server

// Command vmup-app is the vmup desktop app: a window with the VMs and their
// tunnels, and a tray icon that stays when the window is closed. What it does
// is in internal/desktop; this package connects that to Wails.
//
// On Linux it needs cgo and the GTK development files, so there it is only
// compiled with the build tag "desktop".
//
// The build tag "server" makes a version for testing instead, which has no
// window or tray icon and serves the user interface to a browser. See
// TESTING.md.
package main

import (
	"embed"
	"flag"
	"fmt"
	"log"
	"os"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/vindhyadatascience/vmup/internal/desktop"
	"github.com/vindhyadatascience/vmup/internal/pty"
)

// version is set by the Taskfile with -X main.version.
var version = "dev"

// frontend/dist holds only .gitkeep until the frontend is built, which is
// enough to compile this package.
//
//go:embed all:frontend/dist
var frontend embed.FS

func init() {
	application.RegisterEvent[desktop.State](desktop.EventState)
	application.RegisterEvent[[]desktop.Line](desktop.EventLines)
	application.RegisterEvent[pty.Output](desktop.EventTerm)
}

func main() {
	// Unknown arguments are ignored: the system may pass some of its own.
	flags := flag.NewFlagSet("vmup-app", flag.ContinueOnError)
	showVersion := flags.Bool("version", false, "print the version and exit")
	_ = flags.Parse(os.Args[1:])
	if *showVersion {
		fmt.Println("vmup-app", version)
		return
	}

	if err := run(); err != nil {
		log.Fatal(err)
	}
}

// options returns what the window and the browser version have in common.
func options(svc *desktop.App) application.Options {
	return application.Options{
		Name:        "vmup",
		Description: "Manage Google Cloud VMs and their tunnels",
		Services:    []application.Service{application.NewService(svc)},
		Assets:      application.AssetOptions{Handler: application.AssetFileServerFS(frontend)},
		OnShutdown:  svc.Stop,
	}
}
