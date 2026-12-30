//go:build desktop

package main

import "github.com/godbus/dbus/v5"

// trayBus connects to the session bus, over which Linux shows tray icons, and
// returns whether the connection still stands. Wails uses the same connection and
// panics when it sets the icon without one: there is none in a container, over SSH
// or with some small window managers.
// Reported as https://github.com/wailsapp/wails/issues/6941.
func trayBus() (alive func() bool, err error) {
	conn, err := dbus.SessionBus()
	if err != nil {
		return nil, err
	}
	return conn.Connected, nil
}
