//go:build !windows

package tunnel

import (
	"net"
	"os"
	"os/exec"
	"strconv"
	"testing"
	"time"

	"github.com/vindhyadatascience/vmup/internal/config"
)

// fakeTunnel stands in for a tunnel another vmup process started: a live
// process, a bound local port and a PID file. It returns the port.
func fakeTunnel(t *testing.T, vm, remote string) (string, *exec.Cmd) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	cmd := exec.Command("sleep", "60")
	setSysProcAttr(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	t.Cleanup(func() { _ = cmd.Process.Kill(); <-done })

	port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	if err := os.MkdirAll(config.ProjectDir(vm), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := config.WriteTFVars(config.ProjectDir(vm)+"/terraform.tfvars", config.Config{VMName: vm}); err != nil {
		t.Fatal(err)
	}
	writePIDFile(pidFilePath(vm, port, remote), cmd.Process.Pid)
	return port, cmd
}

func waitGone(t *testing.T, m *Manager, vm string) {
	t.Helper()
	for range 100 {
		if len(m.ActivePIDsForVM(vm)) == 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("tunnel still listed")
}

func TestRefreshSeesOtherProcesses(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m := NewManager()
	port, cmd := fakeTunnel(t, "vmup-test-vm", "8787")
	if n := len(m.ActivePIDsForVM("vmup-test-vm")); n != 0 {
		t.Fatalf("%d tunnels before Refresh", n)
	}
	m.Refresh()
	if pid := m.ActivePIDsForVM("vmup-test-vm")[port+":8787"]; pid != cmd.Process.Pid {
		t.Fatalf("pid %d, want %d", pid, cmd.Process.Pid)
	}

	_ = cmd.Process.Kill()
	waitGone(t, m, "vmup-test-vm")
	if _, err := os.Stat(pidFilePath("vmup-test-vm", port, "8787")); !os.IsNotExist(err) {
		t.Error("PID file of the dead tunnel left behind")
	}
}

func TestStalePIDKeepsNewerFile(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	port, cmd := fakeTunnel(t, "vmup-test-vm", "8787")
	m := NewManager()
	// Another process replaces the tunnel after this one sees it.
	_ = cmd.Process.Kill()
	path := pidFilePath("vmup-test-vm", port, "8787")
	writePIDFile(path, os.Getpid())
	waitGone(t, m, "vmup-test-vm")
	if _, err := os.Stat(path); err != nil {
		t.Error("removed another process's PID file:", err)
	}
}

func TestStopTunnel(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m := NewManager()
	gone, _ := fakeTunnel(t, "vmup-test-vm", "8787")
	kept, _ := fakeTunnel(t, "vmup-test-vm", "8888")
	m.StopTunnel("vmup-test-vm", config.PortPair{Local: gone, Remote: "8787"})
	up := m.ActivePIDsForVM("vmup-test-vm")
	if len(up) != 1 || up[kept+":8888"] == 0 {
		t.Errorf("up %v, want only %s", up, kept)
	}
	if _, err := os.Stat(pidFilePath("vmup-test-vm", gone, "8787")); !os.IsNotExist(err) {
		t.Error("PID file of the closed tunnel left behind")
	}
}

func TestStopTransferTunnel(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m := NewManager()
	fakeTunnel(t, "vmup-test-vm", TransferRemotePort)
	other, _ := fakeTunnel(t, "vmup-test-vm2", TransferRemotePort)
	m.StopTransferTunnel("vmup-test-vm")
	waitGone(t, m, "vmup-test-vm")
	if got := m.TransferTunnelPort("vmup-test-vm2"); got != other {
		t.Errorf("the other VM's transfer tunnel is gone (port %q)", got)
	}
}

func TestStopTransferTunnelsSparesOtherProcesses(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m := NewManager()
	port, _ := fakeTunnel(t, "vmup-test-vm", TransferRemotePort)
	m.Refresh()
	m.StopTransferTunnels()
	if got := m.TransferTunnelPort("vmup-test-vm"); got != port {
		t.Fatalf("closed another process's transfer tunnel (port %q)", got)
	}
	// Once this process uses it, it is this process's to close.
	if got := m.ReuseTransferTunnel("vmup-test-vm"); got != port {
		t.Fatalf("reuse returned %q", got)
	}
	m.StopTransferTunnels()
	waitGone(t, m, "vmup-test-vm")
}
