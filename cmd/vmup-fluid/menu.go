//go:build !linux || desktop

package main

import (
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
)

// menuBar is the menu bar of macOS. It has to be the app's own: the standard one
// closes the window with Command-W, also when a terminal is meant, and reloads it
// with Command-R. closeWindow does the former when there is no terminal to close.
func menuBar(s *screen, closeWindow func()) *application.Menu {
	bar := application.NewMenu()
	add := func(m *application.Menu, name, key string, shift bool) {
		accelerator := "CmdOrCtrl+" + key
		if shift {
			accelerator = "CmdOrCtrl+Shift+" + key
		}
		m.Add(name).SetAccelerator(accelerator).OnClick(func(*application.Context) {
			s.post(func() {
				if !s.shortcut(fluidui.Key(key), fluidui.Modifiers{Meta: true, Shift: shift}) && key == "w" {
					if s.dialog != "" {
						s.closeDialog()
					} else if s.state.Question == nil {
						go closeWindow()
					}
				}
			})
		})
	}
	bar.AddRole(application.AppMenu)
	file := bar.AddSubmenu("File")
	add(file, "New VM…", "n", false)
	add(file, "New Terminal", "t", false)
	file.AddSeparator()
	add(file, "Settings…", ",", false)
	file.AddSeparator()
	add(file, "Close", "w", false)
	bar.AddRole(application.EditMenu)
	view := bar.AddSubmenu("View")
	add(view, "Search or Run a Command…", "k", false)
	add(view, "Find in the Terminal", "f", false)
	add(view, "Refresh", "r", false)
	add(view, "Only the Terminal", "f", true)
	view.AddSeparator()
	add(view, "Keyboard Shortcuts", "/", false)
	bar.AddRole(application.WindowMenu)
	return bar
}
