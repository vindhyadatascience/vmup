//go:build !linux || desktop

// Command vmup-app is the vmup desktop app: a window with the VMs and their
// tunnels, and a tray icon that stays when the window is closed. What it does
// is in internal/desktop; this package connects that to Wails.
//
// On Linux it needs cgo and the GTK development files, so there it is only
// compiled with the build tag "desktop".
package main

import (
	"embed"
	"flag"
	"fmt"
	"log"
	"os"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/vindhyadatascience/vmup/internal/core"
	"github.com/vindhyadatascience/vmup/internal/desktop"
)

// version is set by the Taskfile with -X main.version.
var version = "dev"

// appID keeps a second copy from starting. Development builds have their own,
// so that they run beside an installed app.
var appID = "com.vindhyadatascience.vmup"

// frontend/dist holds only .gitkeep until the frontend is built, which is
// enough to compile this package.
//
//go:embed all:frontend/dist
var frontend embed.FS

func init() {
	application.RegisterEvent[desktop.State](desktop.EventState)
	application.RegisterEvent[[]desktop.Line](desktop.EventLines)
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

	var (
		app    *application.App
		window *application.WebviewWindow
		tray   *trayIcon
	)
	show := func() {
		if window.IsMinimised() {
			window.UnMinimise()
		}
		window.Show().Focus()
	}
	svc := desktop.New(core.New("app"), version, desktop.Hooks{
		Emit:         func(name string, data any) { app.Event.Emit(name, data) },
		StateChanged: func(st desktop.State) { tray.update(st) },
		Show:         show,
		OpenURL:      func(url string) error { return app.Browser.OpenURL(url) },
		Quit:         func() { app.Quit() },
	})

	app = application.New(application.Options{
		Name:        "vmup",
		Description: "Manage Google Cloud VMs and their tunnels",
		Services:    []application.Service{application.NewService(svc)},
		Assets:      application.AssetOptions{Handler: application.AssetFileServerFS(frontend)},
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID:               appID,
			OnSecondInstanceLaunch: func(application.SecondInstanceData) { show() },
		},
		ShouldQuit: svc.ConfirmQuit,
		OnShutdown: svc.Stop,
	})

	window = app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:             "main",
		Title:            "vmup",
		Width:            960,
		Height:           680,
		MinWidth:         640,
		MinHeight:        420,
		BackgroundColour: application.NewRGB(47, 47, 56),
		URL:              "/",
		Mac: application.MacWindow{
			TitleBar:                application.MacTitleBarHiddenInset,
			InvisibleTitleBarHeight: 52,
		},
	})
	// Closing hides the window; the tray icon brings it back.
	window.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		window.Hide()
		e.Cancel()
	})
	window.OnWindowEvent(events.Common.WindowShow, func(*application.WindowEvent) { svc.SetVisible(true) })
	window.OnWindowEvent(events.Common.WindowFocus, func(*application.WindowEvent) { svc.SetVisible(true) })
	window.OnWindowEvent(events.Common.WindowHide, func(*application.WindowEvent) { svc.SetVisible(false) })
	window.OnWindowEvent(events.Common.WindowMinimise, func(*application.WindowEvent) { svc.SetVisible(false) })

	tray = newTray(app, svc, show)
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) { svc.Start() })

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
