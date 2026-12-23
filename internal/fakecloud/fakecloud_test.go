package fakecloud

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/vindhyadatascience/vmup/internal/config"
	"github.com/vindhyadatascience/vmup/internal/core"
)

func setup(t *testing.T) (*core.Core, *Cloud, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home) // so that they are restored
	t.Setenv("USERPROFILE", home)
	c, cloud, err := New(home, "test")
	if err != nil {
		t.Fatal(err)
	}
	cloud.Delay = 0
	c.Confirm = func(core.Question) bool { return true }
	return c, cloud, home
}

func noErr(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// The operations of core agree with what the cloud shows afterwards.
func TestLifecycle(t *testing.T) {
	c, _, _ := setup(t)
	ctx := context.Background()
	status := func(vm, want string) {
		t.Helper()
		got, err := c.VMStatus(ctx, vm)
		noErr(t, err)
		if got.Status != want {
			t.Errorf("%s is %s, want %s", vm, got.Status, want)
		}
	}

	cfg, err := core.LoadVM("training")
	noErr(t, err)
	cfg.VMName, cfg.PortMapping = "new", "9000:9000"
	res, err := c.ApplyVM(ctx, cfg)
	noErr(t, err)
	if !res.Created || len(res.Tunnels) != 1 || res.Tunnels[0].Err != nil {
		t.Errorf("created %+v", res)
	}
	status("new", "RUNNING")

	_, err = c.AttachDisk(ctx, core.AttachOptions{Disk: "scratch", VM: "new", Mount: true})
	noErr(t, err)
	var attached *core.DiskAttachedError
	if err := c.DeleteDisk(ctx, "scratch"); !errors.As(err, &attached) {
		t.Errorf("deleting an attached disk: %v", err)
	}
	noErr(t, c.DetachDisk(ctx, "scratch", "new"))
	noErr(t, c.ResizeDisk(ctx, "scratch", 60))
	d, err := c.DiskStatus(ctx, "scratch")
	noErr(t, err)
	if d.SizeGB != "60" || len(d.Users) != 0 || d.Config.Formatted != "true" {
		t.Errorf("scratch is %+v", d)
	}
	noErr(t, c.DeleteDisk(ctx, "scratch"))
	_, err = c.ImportDisk(ctx, config.DiskConfig{Name: "unmanaged", ProjectID: Project, Zone: zone})
	noErr(t, err)

	noErr(t, c.StopVM(ctx, "new"))
	status("new", "TERMINATED")
	_, err = c.StartVM(ctx, "new")
	noErr(t, err)
	noErr(t, c.DestroyVM(ctx, "new"))
	var missing *core.NotFoundError
	if _, err := c.VMStatus(ctx, "new"); !errors.As(err, &missing) {
		t.Errorf("after destroying it: %v", err)
	}

	if _, err := c.StartVM(ctx, "fail-to-start"); err == nil {
		t.Error("fail-to-start started")
	}
	status("fail-to-start", "TERMINATED")
}

// It must not get at real VMs through the setting for the data directory.
func TestStaysInItsHome(t *testing.T) {
	c, _, home := setup(t)
	ctx := context.Background()
	outside := t.TempDir()
	var invalid *core.InvalidConfigError
	for _, move := range []bool{false, true} {
		if err := c.SetDataDir(ctx, outside, move); !errors.As(err, &invalid) {
			t.Errorf("move %v: %v", move, err)
		}
	}
	noErr(t, c.SetDataDir(ctx, filepath.Join(home, "elsewhere"), true))
	if _, err := os.Stat(filepath.Join(home, "elsewhere", "projects", "analysis")); err != nil {
		t.Error(err)
	}
	// Settings read before New would lead out of its home.
	core.GetSettings()
	if _, _, err := New(outside, "test"); err == nil {
		t.Error("New accepted a data directory outside its home")
	}
	noErr(t, config.SaveSettings(config.Settings{})) // forget them, for other tests
}
