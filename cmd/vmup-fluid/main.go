//go:build !linux || desktop

// Command vmup-fluid is a spike: the vmup desktop app drawn with Wails FluidUI,
// a Go widget toolkit painted on the GPU, instead of React in a web view. It
// shows the VMs, starts and stops them, and has terminals on the same PTY
// manager the React app uses. What it does is in internal/desktop, as for
// cmd/vmup-app; this package only draws it.
//
// On Linux it needs the GTK 4 development files, so there it is only compiled
// with the build tag "desktop". With CGO_ENABLED=0 it needs the tag "purego".
//
// Set WAILS_FLUIDUI_MCP=127.0.0.1:8765 to inspect, drive and screenshot the
// running window over MCP at http://127.0.0.1:8765/mcp (not in production
// builds). Set VMUP_FAKE_CLOUD=1 for a pretend Google Cloud, also not in
// production builds, and VMUP_OFFSCREEN=1 to keep the window off the screen.
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/skins"
	"github.com/wailsapp/wails/v3/pkg/fluidui/window"

	"github.com/vindhyadatascience/vmup/internal/desktop"
	"github.com/vindhyadatascience/vmup/internal/pty"
)

// version is set by the Taskfile with -X main.version.
var version = "dev"

// fakeEnv is the variable that replaces Google Cloud with a pretend one.
const fakeEnv = "VMUP_FAKE_CLOUD"

func main() {
	flags := flag.NewFlagSet("vmup-fluid", flag.ContinueOnError)
	showVersion := flags.Bool("version", false, "print the version and exit")
	_ = flags.Parse(os.Args[1:])
	if *showVersion {
		fmt.Println("vmup-fluid", version)
		return
	}
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	var (
		app *application.App
		win *application.WebviewWindow
	)
	s := newScreen()
	hooks := desktop.Hooks{
		Emit: func(name string, data any) {
			if out, ok := data.(pty.Output); ok && name == desktop.EventTerm {
				s.output(out)
			}
		},
		StateChanged: s.setState,
		Show: func() {
			if win != nil {
				win.Show().Focus()
			}
		},
		OpenURL: func(url string) error { return app.Browser.OpenURL(url) },
		Quit:    func() { app.Quit() },
	}
	c, done, err := newCore(&hooks)
	if err != nil {
		return err
	}
	defer done()
	svc := desktop.New(c, version, hooks)
	s.svc = svc

	app = application.New(application.Options{
		Name:        "vmup",
		Description: "Manage Google Cloud VMs and their tunnels",
		Mac:         application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true},
		OnShutdown: func() { // on macOS the process ends without Run returning
			svc.Stop()
			done()
		},
	})
	options := application.FluidUIWindowOptions{
		Name:      "main",
		Title:     "vmup",
		Width:     1040,
		Height:    700,
		MinWidth:  720,
		MinHeight: 460,
		Content: window.Content(s.content, window.WithView(func(v *window.View) {
			forceTheme(v, os.Getenv("VMUP_THEME"))
			s.attach(v)
			v.Update = s.fit
			// Update is only for fitting the terminals after a layout, which
			// paints anyway: without this the window would look at it 60 times a
			// second, for ever.
			v.NextUpdate = func() time.Duration { return -1 }
		})),
	}
	if os.Getenv("VMUP_OFFSCREEN") == "1" {
		// Far past any display, for automation: it is not in anyone's way, and is
		// drawn even while the screen is locked. macOS moves a window with a frame
		// back onto the screen.
		options.Frameless, options.ShowInactive = true, true
		options.InitialPosition, options.X, options.Y = application.WindowXY, -32000, -32000
	}
	win = app.Window.NewFluidUIWindow(options)
	win.OnWindowEvent(events.Common.WindowShow, func(*application.WindowEvent) { svc.SetVisible(true) })
	win.OnWindowEvent(events.Common.WindowFocus, func(*application.WindowEvent) { svc.SetVisible(true) })
	win.OnWindowEvent(events.Common.WindowMinimise, func(*application.WindowEvent) { svc.SetVisible(false) })
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		svc.SetVisible(true)
		svc.Start()
	})
	return app.Run()
}

// forceTheme draws the window light or dark whatever the desktop is, for
// screenshots: VMUP_THEME=light or dark. Anything else follows the desktop.
func forceTheme(v *window.View, theme string) {
	family, ok := skins.Lookup(skins.Borealis)
	if !ok || theme != "light" && theme != "dark" {
		return
	}
	v.Theme = family.Light
	if theme == "dark" {
		v.Theme = family.Dark
	}
	v.OnSystemPreferences = func(fluidui.SystemPreferences) {}
}
