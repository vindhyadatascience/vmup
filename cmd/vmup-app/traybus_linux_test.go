//go:build desktop

package main

import (
	"bufio"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vindhyadatascience/vmup/internal/desktop"
)

// TestTrayNeedsSessionBus is one test because a connection, once made, is kept.
func TestTrayNeedsSessionBus(t *testing.T) {
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+filepath.Join(t.TempDir(), "none"))
	tray := newTray(nil, nil, nil, nil)
	if tray != nil || tray.usable() {
		t.Fatal("there is a tray icon without a session bus")
	}
	tray.update(desktop.State{}) // does nothing

	daemon := exec.Command("dbus-daemon", "--session", "--nofork", "--print-address")
	out, err := daemon.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := daemon.Start(); err != nil {
		t.Skip("no session bus to try it with: ", err)
	}
	stop := func() { _ = daemon.Process.Kill(); _ = daemon.Wait() }
	defer stop()
	address, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", strings.TrimSpace(address))
	alive, err := trayBus()
	if err != nil || !alive() {
		t.Fatalf("no tray icon with a session bus: %v", err)
	}
	stop()
	for end := time.Now().Add(5 * time.Second); alive(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the tray icon is still used after the session bus went away")
		}
	}
	(&trayIcon{alive: alive}).update(desktop.State{}) // does nothing
}
