//go:build !linux || desktop

// Command vmup-app is the vmup desktop app, drawn with Wails FluidUI, a Go
// widget toolkit painted on the GPU. What it does is in internal/desktop; this
// package only draws it.
// design/desktop.md is its design.
//
// On Linux it needs the GTK 4 development files, so there it is only compiled
// with the build tag "desktop". With CGO_ENABLED=0 it needs the tag "purego".
//
// Set WAILS_FLUIDUI_MCP=127.0.0.1:8765 to inspect, drive and screenshot the
// running window over MCP at http://127.0.0.1:8765/mcp (not in production
// builds). Set VMUP_FAKE_CLOUD=1 for a pretend Google Cloud, also not in
// production builds, and VMUP_OFFSCREEN=1 to keep the window off the screen,
// without a tray icon or notifications.
// VMUP_THEME=light or dark and VMUP_SIZE=800x560 are for screenshots.
// VMUP_DEV_LOOP=1, which "wails3 task dev" sets, makes SIGTERM quit without asking.
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/fluidui/window"

	"github.com/vindhyadatascience/vmup/internal/config"
	"github.com/vindhyadatascience/vmup/internal/desktop"
)

// version is set by the Taskfile with -X main.version.
var version = "dev"

// appID keeps a second copy from starting. Development builds have their own,
// so that they run beside an installed app.
var appID = "com.vindhyadatascience.vmup"

// fakeEnv is the variable that replaces Google Cloud with a pretend one.
const fakeEnv = "VMUP_FAKE_CLOUD"

func main() {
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

func run() error {
	var (
		app   *application.App
		win   *application.WebviewWindow
		tray  *trayIcon
		notes *notifier
	)
	// Without a window on the screen, for automation, there is no icon either, and
	// nothing to come back to once the window is closed.
	offscreen := os.Getenv("VMUP_OFFSCREEN") == "1"
	s := newScreen()
	show := func() {
		if win == nil {
			return
		}
		if win.IsMinimised() {
			win.UnMinimise()
		}
		win.Show().Focus()
	}
	hooks := desktop.Hooks{
		Lines:    s.addLines,
		Terminal: s.output,
		StateChanged: func(st desktop.State) {
			s.setState(st)
			tray.update(st)
			if notes != nil {
				notes.update(st)
			}
		},
		Show:    show,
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

	opts := application.Options{
		Name:        "vmup",
		Description: "Manage Google Cloud VMs and their tunnels",
		Mac:         application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: offscreen},
		ShouldQuit:  svc.ConfirmQuit,
		OnShutdown: func() { // on macOS the process ends without Run returning
			svc.Stop()
			done()
		},
	}
	if mode := os.Getenv(fakeEnv); mode == "" || mode == "0" {
		opts.SingleInstance = &application.SingleInstanceOptions{
			UniqueID:               appID,
			OnSecondInstanceLaunch: func(application.SecondInstanceData) { show() },
		}
	}
	if !offscreen {
		system := newSystemNotices(func(op int, started int64) {
			show()
			s.post(func() { s.showNotice(op, started) })
		})
		opts.Services = []application.Service{application.NewService(system)}
		notes = &notifier{looking: func() bool { return win.IsVisible() && win.IsFocused() }, send: system.send, ask: system.ask}
	}
	app = application.New(opts)
	if os.Getenv("VMUP_DEV_LOOP") == "1" {
		// The next build waits for this one to end, and nobody may be there to answer.
		restart := make(chan os.Signal, 1)
		signal.Notify(restart, syscall.SIGTERM)
		go func() {
			<-restart
			svc.Stop() // after which ConfirmQuit does not ask
			app.Quit()
		}()
	}
	s.setClipboard = app.Clipboard.SetText
	s.pickPath = func(folder bool, from string) (string, error) {
		d := app.Dialog.OpenFile().CanChooseFiles(!folder).CanChooseDirectories(folder).CanCreateDirectories(folder)
		if strings.TrimSpace(from) != "" {
			from = config.CanonicalPath(from)
			if info, err := os.Stat(from); err == nil && !info.IsDir() {
				from = filepath.Dir(from)
			}
			d.SetDirectory(from)
		}
		return d.AttachToWindow(win).PromptForSingleSelection()
	}
	width, height := 1040, 700
	if size := os.Getenv("VMUP_SIZE"); size != "" {
		if _, err := fmt.Sscanf(size, "%dx%d", &width, &height); err != nil {
			return fmt.Errorf("VMUP_SIZE is %q; use one like 800x560", size)
		}
	}
	options := application.FluidUIWindowOptions{
		Name:           "main",
		Title:          "vmup",
		Width:          width,
		Height:         height,
		MinWidth:       720,
		MinHeight:      460,
		EnableFileDrop: true,
		Mac:            application.MacWindow{TitleBar: application.MacTitleBarHiddenInset},
		Content: window.Content(s.content, window.WithView(func(v *window.View) {
			s.attach(v, os.Getenv("VMUP_THEME"))
			v.Update = s.update
			// Update is only for what follows from a layout, which
			// paints anyway: without this the window would look at it 60 times a
			// second, for ever.
			v.NextUpdate = func() time.Duration { return -1 }
		}), window.Theme(look())),
	}
	if offscreen {
		// Far past any display, for automation: it is not in anyone's way, and is
		// drawn even while the screen is locked. macOS moves a window with a frame
		// back onto the screen.
		s.offscreen = true
		options.Frameless, options.ShowInactive = true, true
		options.InitialPosition, options.X, options.Y = application.WindowXY, -32000, -32000
	}
	if runtime.GOOS == "darwin" {
		app.Menu.Set(menuBar(s, func() { win.Close() }))
	}
	win = app.Window.NewFluidUIWindow(options)
	win.OnWindowEvent(events.Common.WindowShow, func(*application.WindowEvent) { svc.SetVisible(true) })
	win.OnWindowEvent(events.Common.WindowFocus, func(*application.WindowEvent) { svc.SetVisible(true) })
	win.OnWindowEvent(events.Common.WindowHide, func(*application.WindowEvent) { svc.SetVisible(false) })
	win.OnWindowEvent(events.Common.WindowMinimise, func(*application.WindowEvent) { svc.SetVisible(false) })
	if !offscreen {
		// Closing hides the window, with its terminals; the icon brings it back.
		// Without one it quits, which may ask first in the window.
		win.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
			e.Cancel()
			if tray.usable() {
				win.Hide()
			} else {
				app.Quit()
			}
		})
		tray = newTray(app, svc, show, func(vm string) {
			show()
			s.post(func() { s.go_(place{pageMachine, vm, tabOverview}) })
		})
	}
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		svc.SetVisible(true)
		svc.Start()
	})
	return app.Run()
}
