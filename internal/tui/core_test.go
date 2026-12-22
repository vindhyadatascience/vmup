package tui

import (
	"context"
	"errors"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/vindhyadatascience/vmup/internal/config"
	"github.com/vindhyadatascience/vmup/internal/core"
	"github.com/vindhyadatascience/vmup/internal/gcloud"
)

type listGCloud struct{ core.GCloud }

func (listGCloud) Instances(context.Context, string) (map[string]gcloud.InstanceInfo, error) {
	return map[string]gcloud.InstanceInfo{"a": {Status: "RUNNING"}}, nil
}

func (listGCloud) Disks(context.Context, string) (map[string]gcloud.DiskInfo, error) {
	return map[string]gcloud.DiskInfo{"data": {Users: []string{"a"}, SizeGB: "50"}}, nil
}

type listTunnels struct{ core.TunnelManager }

func (listTunnels) Refresh() {}
func (listTunnels) ActivePIDsForVM(string) map[string]int {
	return map[string]int{"8787:8787": 1, "2222:22": 2}
}

func TestVMListLoad(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := config.WriteTFVars(filepath.Join(config.ProjectDir("a"), "terraform.tfvars"),
		config.Config{VMName: "a", ProjectID: "p"}); err != nil {
		t.Fatal(err)
	}
	if err := config.WriteDiskTFVars(filepath.Join(config.DiskDir("data"), "terraform.tfvars"),
		config.DiskConfig{Name: "data", ProjectID: "p", SizeGB: "10"}); err != nil {
		t.Fatal(err)
	}
	app := NewApp(&core.Core{GCloud: listGCloud{}, Tunnels: listTunnels{}})
	vms := app.vmlist.load().(vmListLoadedMsg).vms
	if len(vms) != 1 || vms[0].status != "RUNNING" {
		t.Fatalf("vms = %+v", vms)
	}
	if got := vms[0].attachedDisks; len(got) != 1 || got[0] != "data (50 GB, rw)" {
		t.Errorf("disks = %q", got)
	}
	if got := app.vmlist.statusText(vms[0]); got != "RUNNING (2 tunnels, transfer :2222)" {
		t.Errorf("status = %q", got)
	}
}

func TestOpDone(t *testing.T) {
	if msg, ok := opDone(&core.AuthError{Kind: core.AuthADC}).(authNeededMsg); !ok || msg.kind != "adc" {
		t.Errorf("auth error gave %#v", msg)
	}
	boom := errors.New("boom")
	if msg, ok := opDone(boom).(progressDoneMsg); !ok || msg.err != boom {
		t.Errorf("error gave %#v", msg)
	}
	if msg, ok := opDone(nil).(progressDoneMsg); !ok || msg.err != nil {
		t.Errorf("success gave %#v", msg)
	}
}

func TestDiskListLoad(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := config.WriteDiskTFVars(filepath.Join(config.DiskDir("data"), "terraform.tfvars"),
		config.DiskConfig{Name: "data", ProjectID: "p", SizeGB: "10"}); err != nil {
		t.Fatal(err)
	}
	app := NewApp(&core.Core{GCloud: listGCloud{}, Tunnels: listTunnels{}})
	disks := app.disklist.load().(diskListLoadedMsg).disks
	if len(disks) != 1 || disks[0].status.SizeGB != "50" || diskFieldValue(disks[0], "attached") != "a" {
		t.Fatalf("disks = %+v", disks)
	}
}

// After a login the operation that needed it runs again, with what the user
// entered for it.
func TestRetryAfterLogin(t *testing.T) {
	app := *NewApp(&core.Core{})
	app.diskForm = newDiskCreateModel("")
	model, _ := app.updateDiskCreate(diskFormDoneMsg{cfg: config.DiskConfig{Name: "Bad Name"}})
	_, cmd := model.(App).Update(authRetryMsg{})
	if cmd == nil {
		t.Fatal("nothing to retry")
	}
	var invalid *core.InvalidConfigError
	if msg, ok := cmd().(progressDoneMsg); !ok || !errors.As(msg.err, &invalid) {
		t.Errorf("retry gave %#v", msg)
	}
}

func TestConnectInWindow(t *testing.T) {
	var app tea.Model = *NewApp(&core.Core{})
	app, _ = app.Update(terminalOpenedMsg{name: "Kitty"})
	if v := app.(App).vmlist; v.flashMsg != "Connecting in Kitty" || v.flashIsError {
		t.Errorf("message %q", v.flashMsg)
	}
	app, _ = app.Update(terminalOpenedMsg{err: errors.New("boom")})
	if v := app.(App).vmlist; v.flashMsg != "boom" || !v.flashIsError {
		t.Errorf("message %q", v.flashMsg)
	}
}

// A preferred terminal that was uninstalled stays selected.
func TestTerminalOptions(t *testing.T) {
	options := terminalOptions("gone")
	if last := options[len(options)-1]; options[0].Value != "" || last.Value != "gone" {
		t.Errorf("options %v", options)
	}
}

// Everything the TUI does to Google Cloud goes through core.
func TestImportsOnlyCore(t *testing.T) {
	out, err := exec.Command("go", "list", "-f", `{{join .Imports "\n"}}`, ".").Output()
	if err != nil {
		t.Skip("go list:", err)
	}
	for _, pkg := range strings.Fields(string(out)) {
		switch path.Base(pkg) {
		case "gcloud", "terraform", "tunnel", "assets", "exec":
			t.Errorf("internal/tui imports %s", pkg)
		}
	}
}
