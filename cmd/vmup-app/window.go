//go:build !server && (!linux || desktop)

package main

import (
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/vindhyadatascience/vmup/internal/core"
	"github.com/vindhyadatascience/vmup/internal/desktop"
)

// appID keeps a second copy from starting. Development builds have their own,
// so that they run beside an installed app.
var appID = "com.vindhyadatascience.vmup"

// run runs the app with its window and tray icon.
func run() error {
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

	opts := options(svc)
	opts.SingleInstance = &application.SingleInstanceOptions{
		UniqueID:               appID,
		OnSecondInstanceLaunch: func(application.SecondInstanceData) { show() },
	}
	opts.ShouldQuit = svc.ConfirmQuit
	app = application.New(opts)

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

	return app.Run()
}
