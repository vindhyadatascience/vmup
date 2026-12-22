package tui

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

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
