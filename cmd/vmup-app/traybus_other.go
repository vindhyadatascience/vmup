//go:build !linux

package main

// trayBus is for Linux. Elsewhere a tray icon needs nothing.
func trayBus() (alive func() bool, err error) {
	return func() bool { return true }, nil
}
