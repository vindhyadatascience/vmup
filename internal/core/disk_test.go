package core

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/vindhyadatascience/vmup/assets"
	"github.com/vindhyadatascience/vmup/internal/config"
	"github.com/vindhyadatascience/vmup/internal/gcloud"
)

// do records a call, and fails if it is the one meant to.
func (g *fakeGCloud) do(format string, args ...any) error {
	s := fmt.Sprintf(format, args...)
	g.call(s)
	if s == g.failOn {
		return errors.New("boom")
	}
	return nil
}

func (g *fakeGCloud) Disk(_ context.Context, cfg config.DiskConfig) (gcloud.DiskInfo, error) {
	if g.diskErr != nil {
		return gcloud.DiskInfo{}, g.diskErr
	}
	info, ok := g.disks[cfg.Name]
	if !ok {
		return info, fmt.Errorf("%w: 404", gcloud.ErrDiskNotFound)
	}
	return info, nil
}
func (g *fakeGCloud) AttachDisk(_ context.Context, vm config.Config, disk, mode string) error {
	return g.do("attach %s %s %s", disk, vm.VMName, mode)
}
func (g *fakeGCloud) DetachDisk(_ context.Context, vm config.Config, disk string) error {
	return g.do("detach %s %s %s/%s", disk, vm.VMName, vm.ProjectID, vm.Zone)
}
func (g *fakeGCloud) FindDiskDevice(_ context.Context, vm config.Config, disk string, onRetry func(int)) (string, error) {
	if onRetry != nil {
		onRetry(1)
	}
	return "/dev/sdb", g.do("find %s %s", disk, vm.VMName)
}
func (g *fakeGCloud) FilesystemType(context.Context, config.Config, string) (string, error) {
	return g.fsType, g.fsErr
}
func (g *fakeGCloud) FormatDisk(_ context.Context, _ config.Config, device, fsType string) error {
	return g.do("format %s %s", device, fsType)
}
func (g *fakeGCloud) MountDisk(_ context.Context, _ config.Config, device, mountPoint, mode string) error {
	return g.do("mount %s %s %s", device, mountPoint, mode)
}
func (g *fakeGCloud) UnmountDisk(_ context.Context, vm config.Config, device string) error {
	return g.do("unmount %s %s", device, vm.VMName)
}
func (g *fakeGCloud) ConfigureFstab(_ context.Context, _ config.Config, _, mountPoint, fsType, mode string) error {
	return g.do("fstab %s %s %s", mountPoint, fsType, mode)
}
func (g *fakeGCloud) SetMountOwnership(_ context.Context, _ config.Config, mountPoint, owner string) error {
	return g.do("chown %s %s", mountPoint, owner)
}
func (g *fakeGCloud) Copy(_ context.Context, vm config.Config, spec TransferSpec, out io.Writer) error {
	_, _ = io.WriteString(out, "50%\r100%\n")
	return g.do("copy %s %s %s %s recurse=%v", spec.Direction, vm.VMName, spec.Local, spec.Remote, spec.Recurse)
}

func testDisk(name string) config.DiskConfig {
	return config.DiskConfig{Name: name, ProjectID: "proj", Zone: "us-central1-a", DiskType: "pd-balanced", SizeGB: "50"}
}

func addDisk(t *testing.T, e *env, cfg config.DiskConfig, users ...string) {
	t.Helper()
	noErr(t, config.WriteDiskTFVars(diskTFVarsPath(cfg.Name), cfg))
	if e.g.disks == nil {
		e.g.disks = map[string]gcloud.DiskInfo{}
	}
	e.g.disks[cfg.Name] = gcloud.DiskInfo{Status: "READY", SizeGB: cfg.SizeGB, DiskType: cfg.DiskType, Users: users}
}

func mainTF(t *testing.T, disk string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(config.DiskDir(disk), "main.tf"))
	noErr(t, err)
	return string(data)
}

func TestListDisks(t *testing.T) {
	e := setup(t)
	addDisk(t, e, testDisk("a"), "vm")
	e.g.disks["a"] = gcloud.DiskInfo{Status: "READY", SizeGB: "80", DiskType: "pd-ssd", Users: []string{"vm"}}
	addDisk(t, e, testDisk("gone"))
	delete(e.g.disks, "gone")
	e.g.status["vm"] = "RUNNING"
	e.g.instDisks = map[string][]gcloud.AttachedDisk{"vm": {{DiskName: "a", Mode: "READ_WRITE"}}}

	disks, err := e.ListDisks(bg)
	noErr(t, err)
	wantEqual(t, "disks", disks, []Disk{
		{Config: testDisk("a"), Status: "READY", Users: []string{"vm"}, Mode: "rw", SizeGB: "80", DiskType: "pd-ssd"},
		{Config: testDisk("gone"), Status: "UNKNOWN"},
	})
	one, err := e.DiskStatus(bg, "a")
	noErr(t, err)
	wantEqual(t, "DiskStatus", one, disks[0])
	_, err = e.DiskStatus(bg, "../a")
	wantAs[*NotFoundError](t, err)
}

func TestDiskAndVMChoices(t *testing.T) {
	e := setup(t)
	for _, name := range []string{"on", "off", "far"} {
		cfg := testConfig(name)
		if name == "far" {
			cfg.Zone = "us-central1-b"
		}
		addVM(t, cfg)
		e.g.status[name] = "RUNNING"
	}
	e.g.status["off"] = "TERMINATED"
	addDisk(t, e, testDisk("a"))
	elsewhere := testDisk("b")
	elsewhere.ProjectID = "other"
	addDisk(t, e, elsewhere)

	vms, err := e.VMsForDisk(bg, "a")
	noErr(t, err)
	if len(vms) != 1 || vms[0].Config.VMName != "on" {
		t.Errorf("vms %+v", vms)
	}
	disks, err := DisksForVM("off")
	noErr(t, err)
	wantEqual(t, "disks", disks, []config.DiskConfig{testDisk("a")})
}

func TestCreateDisk(t *testing.T) {
	e := setup(t)
	var asked Question
	e.Confirm = func(q Question) bool { asked = q; return true }
	noErr(t, e.CreateDisk(bg, testDisk("a")))
	if asked.Action != ActionCreateDisk || !asked.DiskPlan.Create || asked.DiskPlan.ToGB != 50 || asked.DiskPlan.MonthlyUSD != 5 {
		t.Errorf("asked %+v %+v", asked, asked.DiskPlan)
	}
	wantEqual(t, "terraform", e.tf.calls, []string{"init a", "apply a"})
	saved, err := LoadDisk("a")
	noErr(t, err)
	wantEqual(t, "saved", saved, testDisk("a"))
	wantEqual(t, "main.tf", mainTF(t, "a"), assets.DiskTF)
	wantEqual(t, "log", e.log, []string{
		"Checking GCP authentication...",
		"GCP authentication verified.",
		"Checking Terraform installation...",
		"Running terraform init...",
		"tf init",
		"Running terraform apply...",
		"tf apply",
		"Data disk 'a' created successfully.",
	})

	// It exists now, so creating it again could only damage it. If creating it
	// had failed, trying again would be fine.
	noErr(t, e.CreateDisk(bg, testDisk("a")))
	addDisk(t, e, testDisk("a"))
	wantAs[*DiskExistsError](t, e.CreateDisk(bg, testDisk("a")))
}

func TestCreateDiskRejectsBadConfig(t *testing.T) {
	e := setup(t)
	for name, edit := range map[string]func(*config.DiskConfig){
		"traversal": func(c *config.DiskConfig) { c.Name = "../x" },
		"no zone":   func(c *config.DiskConfig) { c.Zone = "" },
		"injection": func(c *config.DiskConfig) { c.ProjectID = "a\"\nzone=\"b" },
		"too small": func(c *config.DiskConfig) { c.SizeGB = "9" },
		"no number": func(c *config.DiskConfig) { c.SizeGB = "big" },
		"no type":   func(c *config.DiskConfig) { c.DiskType = "" },
	} {
		cfg := testDisk("a")
		edit(&cfg)
		if err := e.CreateDisk(bg, cfg); err == nil {
			t.Errorf("%s: accepted", name)
		} else {
			wantAs[*InvalidConfigError](t, err)
		}
	}
	if len(e.tf.calls) != 0 {
		t.Errorf("terraform ran: %q", e.tf.calls)
	}
}

func TestImportDisk(t *testing.T) {
	e := setup(t)
	want := config.DiskConfig{Name: "a", ProjectID: "proj", Zone: "us-central1-a"}
	_, err := e.ImportDisk(bg, want)
	wantAs[*NotFoundError](t, err)
	wantEqual(t, "text", err.Error(), "disk 'a' not found in project 'proj' zone 'us-central1-a'")
	_, err = LoadDisk("a")
	wantAs[*NotFoundError](t, err)

	e.g.disks = map[string]gcloud.DiskInfo{"a": {SizeGB: "200", DiskType: "pd-ssd"}}
	got, err := e.ImportDisk(bg, want)
	noErr(t, err)
	want.SizeGB, want.DiskType = "200", "pd-ssd"
	wantEqual(t, "config", got, want)
	saved, err := LoadDisk("a")
	noErr(t, err)
	wantEqual(t, "saved", saved, want)
	wantEqual(t, "terraform", e.tf.calls, []string{"init a", "import a"})

	// Another disk of the same name must not displace this one.
	want.Zone = "us-central1-b"
	_, err = e.ImportDisk(bg, want)
	wantAs[*DiskExistsError](t, err)
}

func TestResizeDisk(t *testing.T) {
	e := setup(t)
	addDisk(t, e, testDisk("a"))
	e.g.disks["a"] = gcloud.DiskInfo{SizeGB: "80"} // grown outside vmup

	for _, size := range []int{60, 80} {
		wantAs[*InvalidConfigError](t, e.ResizeDisk(bg, "a", size))
	}
	if len(e.tf.calls) != 0 {
		t.Fatalf("terraform ran: %q", e.tf.calls)
	}
	plan, err := e.PlanResizeDisk(bg, "a", 100)
	noErr(t, err)
	if plan.FromGB != 80 || plan.ToGB != 100 || plan.MonthlyUSD != 10 {
		t.Errorf("plan %+v", plan)
	}
	noErr(t, e.ResizeDisk(bg, "a", 100))
	saved, _ := LoadDisk("a")
	wantEqual(t, "size", saved.SizeGB, "100")
	wantEqual(t, "terraform", e.tf.calls, []string{"init a", "apply a"})
}

func TestDeleteDisk(t *testing.T) {
	e := setup(t)
	addDisk(t, e, testDisk("a"), "vm")
	attached := wantAs[*DiskAttachedError](t, e.DeleteDisk(bg, "a"))
	wantEqual(t, "attached to", attached.VMs, []string{"vm"})
	e.g.diskErr = errors.New("503")
	if err := e.DeleteDisk(bg, "a"); err == nil {
		t.Error("deleted without knowing whether it is attached")
	}
	if len(e.tf.calls) != 0 {
		t.Fatalf("terraform ran: %q", e.tf.calls)
	}
	e.g.diskErr = nil

	addDisk(t, e, testDisk("a"))
	e.tf.fail = "destroy"
	wantAs[*TerraformError](t, e.DeleteDisk(bg, "a"))
	wantEqual(t, "main.tf", mainTF(t, "a"), assets.DiskDeletableTF)
	// Keeping the disk after all protects it again.
	noErr(t, e.ResizeDisk(bg, "a", 60))
	wantEqual(t, "main.tf", mainTF(t, "a"), assets.DiskTF)

	e.tf.fail, e.tf.calls = "", nil
	noErr(t, e.DeleteDisk(bg, "a"))
	wantEqual(t, "terraform", e.tf.calls, []string{"init a", "apply a", "destroy a"})
	wantAs[*NotFoundError](t, e.DeleteDisk(bg, "a"))
}

func TestAttachDisk(t *testing.T) {
	const mnt = "/mnt/disks/a"
	mounted := []string{"unmount /dev/sdb vm", "mount /dev/sdb " + mnt + " rw", "fstab " + mnt + " ext4 rw", "chown " + mnt + " ann"}
	start := []string{"attach a vm rw", "ssh vm", "find a vm"}
	opts := AttachOptions{Disk: "a", VM: "vm", Mount: true, Owner: "ann"}
	for _, tc := range []struct {
		name  string
		edit  func(*env, *AttachOptions)
		calls []string
		res   AttachResult
		fails bool
	}{
		{name: "no mount", edit: func(_ *env, o *AttachOptions) { *o = AttachOptions{Disk: "a", VM: "vm", Mode: "ro"} },
			calls: []string{"attach a vm ro"}, res: AttachResult{Attached: true}},
		{name: "mount", calls: slices.Concat(start, mounted),
			res: AttachResult{Attached: true, Mounted: true, Device: "/dev/sdb"}},
		{name: "blank", edit: func(e *env, _ *AttachOptions) { e.g.fsType = "" },
			calls: slices.Concat(start, []string{"format /dev/sdb ext4"}, mounted),
			res:   AttachResult{Attached: true, Formatted: true, Mounted: true, Device: "/dev/sdb"}},
		{name: "blank, xfs chosen", edit: func(e *env, o *AttachOptions) { e.g.fsType, o.FSType = "", "xfs" },
			calls: slices.Concat(start, []string{"format /dev/sdb xfs", mounted[0], mounted[1], "fstab " + mnt + " xfs rw", mounted[3]}),
			res:   AttachResult{Attached: true, Formatted: true, Mounted: true, Device: "/dev/sdb"}},
		// fstab gets the type that is on the disk, whatever was chosen for formatting.
		{name: "existing xfs", edit: func(e *env, _ *AttachOptions) { e.g.fsType = "xfs" },
			calls: slices.Concat(start, []string{mounted[0], mounted[1], "fstab " + mnt + " xfs rw", mounted[3]}),
			res:   AttachResult{Attached: true, Mounted: true, Device: "/dev/sdb"}},
		{name: "existing ext4, xfs chosen", edit: func(_ *env, o *AttachOptions) { o.FSType = "xfs" },
			calls: slices.Concat(start, mounted), res: AttachResult{Attached: true, Mounted: true, Device: "/dev/sdb"}},
		{name: "reformat", edit: func(_ *env, o *AttachOptions) { o.Format, o.FSType, o.Owner = true, "xfs", "" },
			calls: slices.Concat(start, []string{"format /dev/sdb xfs", mounted[0], mounted[1], "fstab " + mnt + " xfs rw"}),
			res:   AttachResult{Attached: true, Formatted: true, Mounted: true, Device: "/dev/sdb"}},
		{name: "read-only", edit: func(_ *env, o *AttachOptions) { o.Mode, o.MountPoint = "ro", "/data" },
			calls: []string{"attach a vm ro", "ssh vm", "find a vm", mounted[0], "mount /dev/sdb /data ro", "fstab /data ext4 ro"},
			res:   AttachResult{Attached: true, Mounted: true, Device: "/dev/sdb"}},
		{name: "read-only blank", edit: func(e *env, o *AttachOptions) { e.g.fsType, o.Mode = "", "ro" },
			calls: []string{"attach a vm ro", "ssh vm", "find a vm"}, res: AttachResult{Attached: true, Device: "/dev/sdb"}, fails: true},
		// Not knowing whether there is a filesystem must not lead to formatting.
		{name: "check failed", edit: func(e *env, _ *AttachOptions) { e.g.fsErr = errors.New("connection lost") },
			calls: start, res: AttachResult{Attached: true, Device: "/dev/sdb"}, fails: true},
		{name: "attach failed", edit: func(e *env, _ *AttachOptions) { e.g.failOn = "attach a vm rw" },
			calls: start[:1], fails: true},
		{name: "fstab failed", edit: func(e *env, _ *AttachOptions) { e.g.failOn = mounted[2] },
			calls: slices.Concat(start, mounted), res: AttachResult{Attached: true, Mounted: true, Device: "/dev/sdb"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := setup(t)
			addVM(t, testConfig("vm"))
			addDisk(t, e, testDisk("a"))
			e.g.status["vm"], e.g.fsType = "RUNNING", "ext4"
			o := opts
			if tc.edit != nil {
				tc.edit(e, &o)
			}
			res, err := e.Core.AttachDisk(bg, o)
			if (err != nil) != tc.fails {
				t.Errorf("error %v", err)
			}
			if res != tc.res {
				t.Errorf("result %+v, want %+v", res, tc.res)
			}
			wantEqual(t, "gcloud", e.g.calls, tc.calls)
			saved, _ := LoadDisk("a")
			if (saved.Formatted == "true") != tc.res.Formatted {
				t.Errorf("saved formatted = %q", saved.Formatted)
			}
		})
	}
}

func TestAttachDiskRefuses(t *testing.T) {
	e := setup(t)
	addVM(t, testConfig("vm"))
	far := testConfig("far")
	far.Zone = "us-central1-b"
	addVM(t, far)
	addDisk(t, e, testDisk("a"))
	e.g.status["vm"] = "RUNNING"
	for name, o := range map[string]AttachOptions{
		"other zone":       {Disk: "a", VM: "far"},
		"mode":             {Disk: "a", VM: "vm", Mode: "x"},
		"read-only format": {Disk: "a", VM: "vm", Mount: true, Mode: "ro", Format: true},
		"format, no mount": {Disk: "a", VM: "vm", Format: true},
		"relative":         {Disk: "a", VM: "vm", Mount: true, MountPoint: "data"},
		"root":             {Disk: "a", VM: "vm", Mount: true, MountPoint: "//"},
		"dots":             {Disk: "a", VM: "vm", Mount: true, MountPoint: "/mnt/../etc"},
		"injection":        {Disk: "a", VM: "vm", Mount: true, MountPoint: "/mnt; reboot"},
		"owner injection":  {Disk: "a", VM: "vm", Mount: true, Owner: "$(reboot)"},
		"filesystem":       {Disk: "a", VM: "vm", Mount: true, FSType: "ntfs"},
	} {
		_, err := e.Core.AttachDisk(bg, o)
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		wantAs[*InvalidConfigError](t, err)
	}
	e.g.status["vm"] = "TERMINATED"
	_, err := e.Core.AttachDisk(bg, AttachOptions{Disk: "a", VM: "vm", Mount: true})
	wantAs[*NotRunningError](t, err)
	if len(e.g.calls) != 0 {
		t.Errorf("did %q", e.g.calls)
	}
}

func TestDetachDisk(t *testing.T) {
	e := setup(t)
	addDisk(t, e, testDisk("a"), "vm", "off")
	addDisk(t, e, testDisk("b"))
	e.g.status = map[string]string{"vm": "RUNNING", "off": "TERMINATED"}
	const at = " proj/us-central1-a"

	noErr(t, e.Core.DetachDisk(bg, "a", "vm")) // not a VM vmup manages
	wantEqual(t, "one", e.g.calls, []string{"find a vm", "unmount /dev/sdb vm", "detach a vm" + at})
	wantAs[*NotFoundError](t, e.Core.DetachDisk(bg, "a", "--help"))

	e.g.calls, e.g.failOn = nil, "detach a vm"+at
	if err := e.Core.DetachDisk(bg, "a", "vm"); err == nil {
		t.Error("failure not reported")
	}
	e.g.calls = nil
	res, err := e.DetachDiskFromAll(bg, "a")
	noErr(t, err)
	wantEqual(t, "from all", e.g.calls, []string{"find a vm", "unmount /dev/sdb vm", "detach a vm" + at, "detach a off" + at})
	if len(res) != 2 || res[0].Err == nil || res[1].Err != nil {
		t.Errorf("results %+v", res)
	}
	if !slices.Contains(e.log, "Warning: failed to detach 'a' from 'vm': boom") {
		t.Errorf("log %q", e.log)
	}

	e.g.calls = nil
	res, err = e.DetachDisksFromVM(bg, "off", []string{"a", "b"})
	noErr(t, err)
	wantEqual(t, "from VM", e.g.calls, []string{"detach a off" + at, "detach b off" + at})
	if len(res) != 2 || res[1].Disk != "b" {
		t.Errorf("results %+v", res)
	}
}

func TestDiskNilConfirmRefuses(t *testing.T) {
	e := setup(t)
	e.Confirm = nil
	addVM(t, testConfig("vm"))
	addDisk(t, e, testDisk("a"))
	e.g.status["vm"] = "RUNNING"

	for _, err := range []error{
		e.CreateDisk(bg, testDisk("new")),
		e.ResizeDisk(bg, "a", 100),
		e.DeleteDisk(bg, "a"),
	} {
		wantAs[*DeclinedError](t, err)
	}
	_, err := e.Core.AttachDisk(bg, AttachOptions{Disk: "a", VM: "vm", Mount: true, Format: true})
	wantAs[*DeclinedError](t, err)
	wantEqual(t, "text", err.Error(), "format disk a not confirmed; nothing was changed")
	if len(e.tf.calls)+len(e.g.calls) != 0 {
		t.Errorf("did %q %q", e.tf.calls, e.g.calls)
	}
	_, err = LoadDisk("new")
	wantAs[*NotFoundError](t, err)
}

func TestDiskAuthNeeded(t *testing.T) {
	e := setup(t)
	addVM(t, testConfig("vm"))
	addDisk(t, e, testDisk("a"), "vm")
	e.g.noAuth = true
	_, importErr := e.ImportDisk(bg, testDisk("new"))
	_, attachErr := e.Core.AttachDisk(bg, AttachOptions{Disk: "a", VM: "vm"})
	_, planErr := e.PlanResizeDisk(bg, "a", 100)
	_, tunnelErr := e.OpenTransferTunnel(bg, "vm")
	for i, err := range []error{
		e.CreateDisk(bg, testDisk("new")), importErr, e.ResizeDisk(bg, "a", 100), e.DeleteDisk(bg, "a"),
		attachErr, planErr, e.Core.DetachDisk(bg, "a", "vm"), tunnelErr,
		e.Transfer(bg, "vm", TransferSpec{Direction: Download, Local: "x", Remote: "y"}),
	} {
		if a := (*AuthError)(nil); !errors.As(err, &a) || a.Kind != AuthLogin {
			t.Errorf("%d: got %v", i, err)
		}
	}
	e.g.noAuth, e.g.noADC = false, true
	if a := wantAs[*AuthError](t, e.CreateDisk(bg, testDisk("new"))); a.Kind != AuthADC {
		t.Errorf("kind %s", a.Kind)
	}
	if len(e.tf.calls)+len(e.g.calls) != 0 {
		t.Errorf("did %q %q", e.tf.calls, e.g.calls)
	}
}

func TestDiskBusy(t *testing.T) {
	e := setup(t)
	addVM(t, testConfig("vm"))
	addDisk(t, e, testDisk("a"))
	addDisk(t, e, testDisk("b"))
	other := &Core{GCloud: e.g, Terraform: &fakeTerraform{}, Tunnels: e.tun, Confirm: e.Confirm}
	var during []error
	var elsewhere error
	e.tf.onApply = func() {
		_, importErr := other.ImportDisk(bg, testDisk("a"))
		_, attachErr := other.AttachDisk(bg, AttachOptions{Disk: "a", VM: "vm"})
		during = []error{other.DeleteDisk(bg, "a"), other.ResizeDisk(bg, "a", 200),
			other.DetachDisk(bg, "a", "vm"), importErr, attachErr}
		elsewhere = other.ResizeDisk(bg, "b", 200)
	}
	noErr(t, e.ResizeDisk(bg, "a", 100))
	for _, err := range during {
		busy := wantAs[*BusyError](t, err)
		if busy.Resource != "disk a" || busy.Holder.Action != "resize disk" {
			t.Errorf("busy %+v", busy)
		}
	}
	noErr(t, elsewhere)
	noErr(t, other.DeleteDisk(bg, "a"))
}

func TestTransfer(t *testing.T) {
	e := setup(t)
	addVM(t, testConfig("vm"))
	dir := t.TempDir()

	noErr(t, e.Transfer(bg, "vm", TransferSpec{Local: dir, Remote: "~/"}))
	noErr(t, e.Transfer(bg, "vm", TransferSpec{Direction: Download, Local: dir, Remote: "~/x"}))
	wantEqual(t, "gcloud", e.g.calls, []string{
		"copy upload vm " + dir + " ~/ recurse=true",
		"copy download vm " + dir + " ~/x recurse=false",
	})
	if !strings.HasPrefix(e.log[0], "Copying ") || !slices.Contains(e.log, "100%") {
		t.Errorf("log %q", e.log)
	}

	e.g.failOn = "copy download vm " + dir + " ~/x recurse=false"
	err := e.Transfer(bg, "vm", TransferSpec{Direction: Download, Local: dir, Remote: "~/x"})
	if err == nil || err.Error() != "copy failed: boom" {
		t.Errorf("error %v", err)
	}
	for _, spec := range []TransferSpec{{Remote: "~/"}, {Local: dir}, {Local: filepath.Join(dir, "none"), Remote: "~/"}} {
		wantAs[*InvalidConfigError](t, e.Transfer(bg, "vm", spec))
	}
	wantAs[*NotFoundError](t, e.Transfer(bg, "nope", TransferSpec{Local: dir, Remote: "~/"}))
}

func (t *fakeTunnels) FreeTransferPort(int) string { return "2223" }
func (t *fakeTunnels) StartTransferTunnel(cfg config.Config, port string) error {
	return t.StartTunnel(cfg, config.PortPair{Local: port, Remote: "22"})
}
func (t *fakeTunnels) ReuseTransferTunnel(vm string) string {
	for key := range t.up[vm] {
		if local, ok := strings.CutSuffix(key, ":22"); ok {
			return local
		}
	}
	return ""
}
func (t *fakeTunnels) StopTransferTunnels() {
	for _, up := range t.up {
		delete(up, "2223:22")
	}
}

func TestTransferTunnel(t *testing.T) {
	e := setup(t)
	addVM(t, testConfig("vm"))
	if _, ok := e.ReuseTransferTunnel("vm"); ok {
		t.Error("there is no tunnel yet")
	}
	e.tun.fail = map[string]error{"2223": errors.New("no")}
	if _, err := e.OpenTransferTunnel(bg, "vm"); err == nil {
		t.Error("failure not reported")
	}
	e.tun.fail = nil

	opened, err := e.OpenTransferTunnel(bg, "vm")
	noErr(t, err)
	wantEqual(t, "tunnel", opened.Tunnel, Tunnel{VM: "vm", Local: "2223", Remote: "22", PID: 42})
	if len(opened.Commands) != 3 || !strings.Contains(opened.Commands[0], "scp -P 2223") {
		t.Errorf("commands %q", opened.Commands)
	}
	again, err := e.OpenTransferTunnel(bg, "vm")
	noErr(t, err)
	wantEqual(t, "reused", again, opened)

	e.CloseTransferTunnels()
	if up := e.VMTunnels("vm"); len(up) != 0 {
		t.Errorf("still up: %v", up)
	}
}
