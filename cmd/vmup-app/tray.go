//go:build !linux || desktop

package main

import (
	_ "embed"
	"log"
	"runtime"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/vindhyadatascience/vmup/internal/desktop"
)

// The icon is filled while a VM is running and an outline otherwise. The template
// ones are black, for macOS to colour.
var (
	//go:embed build/tray-template.png
	trayTemplate []byte
	//go:embed build/tray-idle-template.png
	trayIdleTemplate []byte
	//go:embed build/tray.png
	trayColour []byte
	//go:embed build/tray-idle.png
	trayIdleColour []byte
)

// trayIcon is the icon in the menu bar or notification area, which stays when the
// window is closed. What its menu says is in internal/desktop.
type trayIcon struct {
	app    *application.App
	svc    *desktop.App
	show   func()
	goTo   func(vm string) // shows the VM's page in the window
	tray   *application.SystemTray
	alive  func() bool        // see trayBus
	items  []desktop.TrayItem // in the menu now
	filled bool
}

// newTray returns nil if the system cannot show an icon.
func newTray(app *application.App, svc *desktop.App, show func(), goTo func(vm string)) *trayIcon {
	alive, err := trayBus()
	if err != nil {
		log.Print("no tray icon, so closing the window quits: ", err)
		return nil
	}
	t := &trayIcon{app: app, svc: svc, show: show, goTo: goTo, tray: app.SystemTray.New(), alive: alive}
	if runtime.GOOS == "windows" {
		// There a click opens the app and a right click the menu.
		t.tray.OnClick(show)
	}
	t.set(svc.State())
	return t
}

// usable reports whether there is an icon to bring a closed window back with.
func (t *trayIcon) usable() bool { return t != nil && t.alive() }

// update brings the icon and its menu up to date with st. Calls must not overlap.
func (t *trayIcon) update(st desktop.State) {
	if !t.usable() {
		return
	}
	if filled := st.Running() > 0; filled != t.filled || !desktop.SameTray(t.svc.TrayMenu(st), t.items) {
		t.set(st)
	}
}

func (t *trayIcon) set(st desktop.State) {
	if filled := st.Running() > 0; t.items == nil || filled != t.filled {
		t.filled = filled
		switch {
		case runtime.GOOS == "darwin" && filled:
			t.tray.SetTemplateIcon(trayTemplate)
		case runtime.GOOS == "darwin":
			t.tray.SetTemplateIcon(trayIdleTemplate)
		case filled:
			t.tray.SetIcon(trayColour)
		default:
			t.tray.SetIcon(trayIdleColour)
		}
	}
	t.items = t.svc.TrayMenu(st)
	t.tray.SetMenu(t.menu())
	t.tray.SetTooltip("vmup: " + desktop.TraySummary(st))
}

func (t *trayIcon) menu() *application.Menu {
	m := application.NewMenu()
	t.add(m, t.items)
	m.AddSeparator()
	m.Add("Show vmup").OnClick(func(*application.Context) { t.show() })
	m.Add("Quit vmup").OnClick(func(*application.Context) { t.app.Quit() })
	return m
}

func (t *trayIcon) add(m *application.Menu, items []desktop.TrayItem) {
	for _, it := range items {
		switch {
		case it.Separator:
			m.AddSeparator()
		case it.Items != nil:
			sub := m.AddSubmenu(it.Label)
			t.add(sub, it.Items)
			if it.VM != "" {
				sub.AddSeparator()
				sub.Add("Show in vmup").OnClick(func(*application.Context) { t.goTo(it.VM) })
			}
		case it.Click == nil:
			m.Add(it.Label).SetEnabled(false)
		default:
			m.Add(it.Label).OnClick(func(*application.Context) { it.Click() })
		}
	}
}
