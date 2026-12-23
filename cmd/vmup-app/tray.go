//go:build !server && (!linux || desktop)

package main

import (
	_ "embed"
	"runtime"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/vindhyadatascience/vmup/internal/desktop"
)

var (
	//go:embed build/tray-template.png
	trayTemplate []byte // black, for macOS to colour
	//go:embed build/tray.png
	trayColour []byte
)

type trayIcon struct {
	app   *application.App
	svc   *desktop.App
	show  func()
	tray  *application.SystemTray
	items []desktop.TrayItem // in the menu now
}

func newTray(app *application.App, svc *desktop.App, show func()) *trayIcon {
	t := &trayIcon{app: app, svc: svc, show: show, tray: app.SystemTray.New()}
	if runtime.GOOS == "darwin" {
		t.tray.SetTemplateIcon(trayTemplate)
	} else {
		t.tray.SetIcon(trayColour)
	}
	if runtime.GOOS == "windows" {
		// There a click opens the app and a right click the menu.
		t.tray.OnClick(show)
	}
	t.tray.SetTooltip("vmup")
	t.items = svc.TrayMenu(svc.State())
	t.tray.SetMenu(t.menu())
	return t
}

// update brings the menu up to date with st. Calls must not overlap.
func (t *trayIcon) update(st desktop.State) {
	items := t.svc.TrayMenu(st)
	if desktop.SameTray(items, t.items) {
		return
	}
	t.items = items
	t.tray.SetMenu(t.menu())
	t.tray.SetTooltip("vmup: " + items[0].Label)
}

func (t *trayIcon) menu() *application.Menu {
	m := application.NewMenu()
	addItems(m, t.items)
	m.AddSeparator()
	m.Add("Show vmup").OnClick(func(*application.Context) { t.show() })
	m.Add("Quit vmup").OnClick(func(*application.Context) { t.app.Quit() })
	return m
}

func addItems(m *application.Menu, items []desktop.TrayItem) {
	for _, it := range items {
		switch {
		case it.Separator:
			m.AddSeparator()
		case it.Items != nil:
			addItems(m.AddSubmenu(it.Label), it.Items)
		case it.Click == nil:
			m.Add(it.Label).SetEnabled(false)
		default:
			m.Add(it.Label).OnClick(func(*application.Context) { it.Click() })
		}
	}
}
