package desktop

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/vindhyadatascience/vmup/internal/config"
	"github.com/vindhyadatascience/vmup/internal/core"
	"github.com/vindhyadatascience/vmup/internal/gcloud"
)

var bg = context.Background()

func (g *fakeGCloud) do(format string, args ...any) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls = append(g.calls, fmt.Sprintf(format, args...))
	return nil
}

func (g *fakeGCloud) Project(context.Context) string           { return "proj" }
func (g *fakeGCloud) Account(context.Context) (string, string) { return "u", "example.com" }
func (g *fakeGCloud) Rates(context.Context, string) core.Rates { return nil }
func (g *fakeGCloud) HourlyRate(context.Context, config.Config) float64 {
	return 0.25
}
func (g *fakeGCloud) MachineTypes(_ context.Context, _, zone string) ([]core.MachineType, error) {
	if zone != "us-central1-a" {
		return nil, errors.New("no such zone")
	}
	return []core.MachineType{
		{Name: "n2-big", GuestCpus: 8, MemoryMB: 65536},
		{Name: "t2a-arm", GuestCpus: 1, MemoryMB: 4096, Architecture: "ARM64"},
		{Name: "e2-highmem-2", GuestCpus: 2, MemoryMB: 16384},
	}, nil
}
func (g *fakeGCloud) Images(_ context.Context, project string) ([]core.Image, error) {
	if g.imgErr != nil {
		return nil, g.imgErr
	}
	return []core.Image{{Project: project, Name: "ours"}}, nil
}
func (g *fakeGCloud) StandardImages(context.Context) ([]core.Image, error) {
	return []core.Image{{Project: config.DefaultImageProject, Name: "ours"}, {Project: "debian-cloud", Name: "debian-12", Family: "debian"}}, nil
}
func (g *fakeGCloud) Disk(_ context.Context, cfg config.DiskConfig) (gcloud.DiskInfo, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	d, ok := g.disks[cfg.Name]
	if !ok {
		return d, gcloud.ErrDiskNotFound
	}
	return d, nil
}
func (g *fakeGCloud) AttachDisk(_ context.Context, vm config.Config, disk, mode string) error {
	return g.do("attach %s %s %s", disk, vm.VMName, mode)
}
func (g *fakeGCloud) DetachDisk(_ context.Context, vm config.Config, disk string) error {
	if vm.VMName == "stuck" {
		return errors.New("boom")
	}
	return g.do("detach %s %s", disk, vm.VMName)
}
func (g *fakeGCloud) FindDiskDevice(context.Context, config.Config, string, func(int)) (string, error) {
	return "/dev/sdb", nil
}
func (g *fakeGCloud) FilesystemType(context.Context, config.Config, string) (string, error) {
	return "ext4", nil
}
func (g *fakeGCloud) FormatDisk(_ context.Context, _ config.Config, _, fsType string) error {
	return g.do("format %s", fsType)
}
func (g *fakeGCloud) MountDisk(_ context.Context, _ config.Config, _, at, mode string) error {
	return g.do("mount %s %s", at, mode)
}
func (g *fakeGCloud) UnmountDisk(context.Context, config.Config, string) error { return nil }
func (g *fakeGCloud) ConfigureFstab(context.Context, config.Config, string, string, string, string) error {
	return nil
}
func (g *fakeGCloud) SetMountOwnership(_ context.Context, _ config.Config, _, owner string) error {
	return g.do("own %s", owner)
}
func (g *fakeGCloud) Copy(ctx context.Context, vm config.Config, spec core.TransferSpec, out io.Writer) error {
	_ = g.do("%s %s recurse=%v progress=%v", spec.Direction, vm.VMName, spec.Recurse, spec.Progress)
	return g.copy(ctx, out)
}

func (t *fakeTunnels) FreeTransferPort(int) string { return "2222" }
func (t *fakeTunnels) StartTransferTunnel(cfg config.Config, port string) error {
	t.set(cfg.VMName, port+":22")
	return nil
}
func (t *fakeTunnels) ReuseTransferTunnel(vm string) string {
	if t.ActivePIDsForVM(vm)["2222:22"] != 0 {
		return "2222"
	}
	return ""
}
func (t *fakeTunnels) StopTransferTunnel(vm string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.up[vm], "2222:22")
}

func (e *env) did() []string {
	e.g.mu.Lock()
	defer e.g.mu.Unlock()
	return slices.Clone(e.g.calls)
}

func (e *env) runs() []string {
	e.tf.mu.Lock()
	defer e.tf.mu.Unlock()
	return slices.Clone(e.tf.runs)
}

func (e *env) addDisk(name, sizeGB string, users ...string) {
	e.t.Helper()
	cfg := config.DiskConfig{Name: name, ProjectID: "proj", Zone: "us-central1-a", DiskType: "pd-ssd", SizeGB: sizeGB}
	if err := config.WriteDiskTFVars(filepath.Join(config.DiskDir(name), "terraform.tfvars"), cfg); err != nil {
		e.t.Fatal(err)
	}
	e.g.mu.Lock()
	if e.g.disks == nil {
		e.g.disks = map[string]gcloud.DiskInfo{}
	}
	e.g.disks[name] = gcloud.DiskInfo{Status: "READY", SizeGB: sizeGB, DiskType: "pd-ssd", Users: users}
	e.g.mu.Unlock()
	e.Refresh()
	e.wait("disk "+name, func(st State) bool {
		return slices.ContainsFunc(st.Disks, func(d DataDisk) bool { return d.Name == name })
	})
}

func must[T any](t *testing.T) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func wantError(t *testing.T, what string, err error, text string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), text) {
		t.Errorf("%s: error %v, want one with %q", what, err, text)
	}
}

func newVMConfig(e *env) VMConfig {
	v := e.NewVMConfig(bg)
	v.Name, v.Image, v.ImageProject = "new", "ours", "images"
	return v
}

func TestCreateVM(t *testing.T) {
	e := setup(t)
	v := newVMConfig(e)
	if v.Project != "proj" || v.Username != "u" || v.UserDomain != "example.com" {
		t.Errorf("suggested %+v", v)
	}
	for text, change := range map[string]func(*VMConfig){
		"there is a VM 'a' already": func(v *VMConfig) { v.Name = "a" },
		"invalid VM name":           func(v *VMConfig) { v.Name = "New VM" },
		"invalid ports":             func(v *VMConfig) { v.Ports = "8787" },
		"invalid boot disk size":    func(v *VMConfig) { v.BootDiskGB = "5" },
		"invalid image":             func(v *VMConfig) { v.Image = " " },
	} {
		bad := v
		change(&bad)
		_, err := e.PlanVM(bg, bad, true)
		wantError(t, text, err, text)
	}

	plan := must[VMPlan](t)(e.PlanVM(bg, v, true))
	if !plan.Create || plan.HourlyUSD != 0.25 || plan.Replaces || len(plan.Changes) != 0 {
		t.Errorf("plan %+v", plan)
	}
	e.g.set("new", "RUNNING")
	op, st := e.ended(e.ApplyVM(plan)) // the plan is approved, so there is no question
	if op.Status != OpDone || op.VM != "new" || op.Title != "Create new" {
		t.Errorf("op %+v", op)
	}
	if vm := find(st, "new"); vm.State != VMRunning || !vm.Ports[0].Up {
		t.Errorf("VM %+v", vm)
	}
	if got := e.runs(); !slices.Equal(got, []string{"apply new"}) {
		t.Errorf("terraform %q", got)
	}
}

func TestRetryCreate(t *testing.T) {
	e := setup(t)
	e.g.set("new", "RUNNING")
	e.tf.err = errors.New("quota exceeded")
	plan := must[VMPlan](t)(e.PlanVM(bg, newVMConfig(e), true))
	op, _ := e.ended(e.ApplyVM(plan))
	if op.Status != OpFailed || !op.CanRetry || !strings.Contains(op.Message, "quota exceeded") {
		t.Fatalf("op %+v", op)
	}
	e.tf.mu.Lock()
	e.tf.err = nil
	e.tf.mu.Unlock()
	// vmup knows the VM by now, but going on with it is not an update to ask about.
	_, err := e.Retry(op.ID)
	if err == nil {
		op, _ = e.ended(op.ID+1, nil)
	}
	if err != nil || op.Status != OpDone {
		t.Errorf("retry: %v, op %+v", err, op)
	}
	if _, err := e.Retry(op.ID); err == nil {
		t.Error("retried what had worked")
	}
}

func TestEditVM(t *testing.T) {
	e := setup(t)
	v := must[VMConfig](t)(e.EditVMConfig(bg, "a"))
	v.MachineType, v.Zone, v.Project = "e2-highmem-2", "elsewhere", "other"
	plan := must[VMPlan](t)(e.PlanVM(bg, v, false))
	if want := []Change{{"machine type", "e2-small", "e2-highmem-2"}}; !reflect.DeepEqual(plan.Changes, want) || plan.Replaces {
		t.Errorf("plan %+v", plan)
	}
	op, st := e.ended(e.ApplyVM(plan))
	if a := find(st, "a"); op.Status != OpDone || a.MachineType != "e2-highmem-2" || a.Zone != "us-central1-a" {
		t.Errorf("op %+v, VM %+v", op, a)
	}
	if info := must[VMInfo](t)(e.VMInfo("a")); info.Password != "secret" {
		t.Errorf("password changed to %q", info.Password)
	}

	v.BootDiskGB = "50"
	if plan := must[VMPlan](t)(e.PlanVM(bg, v, false)); plan.Replaces || len(plan.Changes) != 1 {
		t.Errorf("a boot disk grows in place, but the plan is %+v", plan)
	}
	v.BootDiskGB = "10"
	plan = must[VMPlan](t)(e.PlanVM(bg, v, false))
	if !plan.Replaces {
		t.Error("the plan does not warn that the VM may be replaced")
	}
	// It is not what the user approved if something else changed the VM.
	cfg, _ := core.LoadVM("a")
	cfg.Username = "someone"
	if err := config.WriteTFVars(filepath.Join(config.ProjectDir("a"), "terraform.tfvars"), cfg); err != nil {
		t.Fatal(err)
	}
	id := must[int](t)(e.ApplyVM(plan))
	q := e.question()
	if !strings.Contains(q.Text, "username: someone → u") {
		t.Errorf("question %+v", q)
	}
	e.Answer(q.ID, false)
	if op, _ := e.ended(id, nil); op.Status != OpCancelled {
		t.Errorf("op %+v", op)
	}

	_, err := e.EditVMConfig(bg, "nope")
	wantError(t, "unknown VM", err, "no VM named")
	v.Name = "nope"
	_, err = e.PlanVM(bg, v, false)
	wantError(t, "unknown VM", err, "no VM named")
}

func TestDestroyVM(t *testing.T) {
	e := setup(t)
	id := must[int](t)(e.DestroyVM("a"))
	q := e.question()
	if q.TypeName != "a" || q.Confirm != "Destroy VM" {
		t.Errorf("question %+v", q)
	}
	e.Answer(q.ID, true)
	op, st := e.ended(id, nil)
	if op.Status != OpDone || len(st.VMs) != 1 || !slices.Equal(e.runs(), []string{"destroy a"}) {
		t.Errorf("op %+v, VMs %+v, terraform %q", op, st.VMs, e.runs())
	}
}

func TestImages(t *testing.T) {
	e := setup(t)
	got := e.Images(bg)
	if len(got.Own) != 1 || len(got.Standard) != 1 || got.Standard[0].Name != "debian-12" || got.Notice != "" {
		t.Errorf("images %+v", got)
	}
	e.g.imgErr = errors.New("timeout")
	if got = e.Images(bg); !strings.Contains(got.Notice, "timeout") || e.State().Settings.ImageProject == "" {
		t.Errorf("after a passing error: %+v", got)
	}
	e.g.imgErr = errors.New("API error 403: denied")
	if got = e.Images(bg); !strings.Contains(got.Notice, "no access") || len(got.Standard) != 2 {
		t.Errorf("without access: %+v", got)
	}
	if p := e.State().Settings.ImageProject; p != "" {
		t.Errorf("image project is still %q", p)
	}
}

func TestMachineTypes(t *testing.T) {
	e := setup(t)
	names := func(m MachineTypes) (out []string) {
		for _, mt := range m.Types {
			out = append(out, mt.Name)
		}
		return
	}
	got := e.MachineTypes(bg, "proj", "us-central1-a")
	if want := []string{"e2-highmem-2", "t2a-arm", "n2-big"}; !slices.Equal(names(got), want) || got.Notice != "" {
		t.Errorf("types %+v", got)
	}
	if got.Types[0].Arch != "X86_64" || got.Types[0].MemoryGB != 16 || !got.Types[0].Common || got.Types[1].Common {
		t.Errorf("types %+v", got.Types)
	}
	got = e.MachineTypes(bg, "proj", "nowhere-a")
	if len(got.Types) != len(core.CommonMachineTypes) || !strings.Contains(got.Notice, "no such zone") {
		t.Errorf("fallback %+v", got)
	}
}

func TestDisks(t *testing.T) {
	e := setup(t)
	d := DiskConfig{Name: "data", Project: "proj", Zone: "us-central1-a", Type: "pd-ssd", SizeGB: "100"}
	small := d
	small.SizeGB = "1"
	_, err := e.PlanDisk(bg, small)
	wantError(t, "small disk", err, "invalid disk size")
	plan := must[DiskPlan](t)(e.PlanDisk(bg, d))
	if plan.ToGB != 100 || plan.MonthlyUSD != 17 {
		t.Errorf("plan %+v", plan)
	}
	op, st := e.ended(e.CreateDisk(plan))
	if op.Status != OpDone || op.Disk != "data" || len(st.Disks) != 1 || st.Disks[0].SizeGB != "100" {
		t.Errorf("op %+v, disks %+v", op, st.Disks)
	}

	e.g.mu.Lock()
	e.g.disks = map[string]gcloud.DiskInfo{
		"data": {Status: "READY", SizeGB: "100", DiskType: "pd-ssd"}, "old": {Status: "READY", SizeGB: "70", DiskType: "pd-standard"},
	}
	e.g.mu.Unlock()
	_, err = e.ImportDisk(DiskConfig{Name: "old", Zone: "us-central1-a"})
	wantError(t, "import without project", err, "invalid project ID")
	op, st = e.ended(e.ImportDisk(DiskConfig{Name: "old", Project: "proj", Zone: "us-central1-a"}))
	if op.Status != OpDone || len(st.Disks) != 2 || st.Disks[1].Type != "pd-standard" {
		t.Errorf("op %+v, disks %+v", op, st.Disks)
	}

	_, err = e.PlanResize(bg, "data", "lots")
	wantError(t, "size", err, "whole number")
	_, err = e.PlanResize(bg, "data", "50")
	wantError(t, "shrink", err, "can only grow")
	plan = must[DiskPlan](t)(e.PlanResize(bg, "data", "200"))
	if op, _ := e.ended(e.ResizeDisk(plan)); op.Status != OpDone || plan.FromGB != 100 {
		t.Errorf("op %+v, plan %+v", op, plan)
	}
	// It has grown since the user saw the plan.
	e.g.mu.Lock()
	e.g.disks["data"] = gcloud.DiskInfo{Status: "READY", SizeGB: "150"}
	e.g.mu.Unlock()
	id := must[int](t)(e.ResizeDisk(plan))
	e.Answer(e.question().ID, false)
	if op, _ := e.ended(id, nil); op.Status != OpCancelled {
		t.Errorf("op %+v", op)
	}

	id = must[int](t)(e.DeleteDisk("old"))
	q := e.question()
	if q.TypeName != "old" {
		t.Errorf("question %+v", q)
	}
	e.Answer(q.ID, true)
	if op, st := e.ended(id, nil); op.Status != OpDone || len(st.Disks) != 1 {
		t.Errorf("op %+v, disks %+v", op, st.Disks)
	}
	want := []string{"apply data", "import old", "apply data", "apply old", "destroy old"}
	if got := e.runs(); !slices.Equal(got, want) {
		t.Errorf("terraform %q", got)
	}
}

func TestAttachAndDetach(t *testing.T) {
	e := setup(t)
	e.addDisk("data", "100")
	_, err := e.AttachDisk(Attachment{Disk: "data", VM: "a", Mount: true, MountPoint: "data"})
	wantError(t, "relative mount point", err, "invalid mount point")

	op, _ := e.ended(e.AttachDisk(Attachment{Disk: "data", VM: "a", Mount: true, Owner: "u"}))
	if op.Status != OpDone || op.VM != "a" || op.Disk != "data" {
		t.Errorf("op %+v", op)
	}
	id := must[int](t)(e.AttachDisk(Attachment{Disk: "data", VM: "a", Mount: true, Format: true, FSType: "xfs"}))
	q := e.question()
	if q.Confirm != "Erase and Format" {
		t.Errorf("question %+v", q)
	}
	e.Answer(q.ID, true)
	e.ended(id, nil)
	e.ended(e.AttachDisk(Attachment{Disk: "data", VM: "a", ReadOnly: true, Format: true})) // format counts only with mount
	want := []string{"attach data a rw", "mount /mnt/disks/data rw", "own u",
		"attach data a rw", "format xfs", "mount /mnt/disks/data rw", "attach data a ro"}
	if got := e.did(); !slices.Equal(got, want) {
		t.Errorf("calls %q", got)
	}

	e.addDisk("shared", "10", "a", "b", "stuck")
	e.g.calls = nil
	e.ended(e.DetachDisk("data", "a"))
	op, _ = e.ended(e.DetachDisk("shared", ""))
	if op.Status != OpPartial || op.Message != "1 of 3 could not be detached" {
		t.Errorf("op %+v", op)
	}
	op, _ = e.ended(e.DetachDisks("a", []string{"data", "shared"}))
	if op.Status != OpDone || op.Title != "Detach 2 disks from a" {
		t.Errorf("op %+v", op)
	}
	want = []string{"detach data a", "detach shared a", "detach shared b", "detach data a", "detach shared a"}
	if got := e.did(); !slices.Equal(got, want) {
		t.Errorf("calls %q", got)
	}
}

func TestCopyFiles(t *testing.T) {
	e := setup(t)
	_, err := e.CopyFiles(Copy{VM: "a", Local: "/does/not/exist", Remote: "~/"})
	wantError(t, "missing file", err, "invalid local path")

	halfway, finish := make(chan bool), make(chan bool)
	e.g.copy = func(ctx context.Context, out io.Writer) error {
		_, _ = io.WriteString(out, "\rdata.csv  0%    0     0.0KB/s   --:-- ETA\rdata.csv  45%   12MB   3.1MB/s   00:10 ETA\r")
		close(halfway)
		select {
		case <-finish:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	dir := t.TempDir()
	id := must[int](t)(e.CopyFiles(Copy{VM: "a", Local: dir, Remote: "~/"}))
	<-halfway
	st := e.wait("progress", func(st State) bool { return findOp(st, id).Progress != nil && findOp(st, id).Progress.Percent == 45 })
	if p := *findOp(st, id).Progress; p.File != "data.csv" || p.Detail != "12MB, 3.1MB/s, 00:10 ETA" {
		t.Errorf("progress %+v", p)
	}
	// The VM can be used meanwhile, but not stopped.
	if op, _ := e.ended(e.StartTunnels("a")); op.Status != OpDone {
		t.Errorf("tunnels beside a copy: %+v", op)
	}
	_, err = e.StopVM("a")
	wantError(t, "stop during a copy", err, "still running")
	close(finish)
	if op, _ := e.ended(id, nil); op.Status != OpDone || op.Progress != nil || op.Title != "Copy "+filepath.Base(dir)+" to a" {
		t.Errorf("op %+v", op)
	}
	op, _ := e.ended(func() (int, error) {
		e.g.mu.Lock()
		e.g.copy = func(context.Context, io.Writer) error { return nil }
		e.g.mu.Unlock()
		return e.CopyFiles(Copy{VM: "a", Download: true, Local: dir, Remote: "~/results"})
	}())
	if op.Title != "Copy results to this computer" {
		t.Errorf("op %+v", op)
	}
	if got, want := e.did(), []string{"upload a recurse=true progress=true", "download a recurse=false progress=true"}; !slices.Equal(got, want) {
		t.Errorf("calls %q", got)
	}
}

func TestTransferTunnel(t *testing.T) {
	e := setup(t)
	if got := e.TransferCommands("a"); len(got) != 0 {
		t.Errorf("commands without a tunnel: %q", got)
	}
	e.ended(e.OpenTransferTunnel("a"))
	e.refreshTunnels()
	if got := e.TransferCommands("a"); len(got) != 3 || !strings.Contains(got[0], "-P 2222") {
		t.Errorf("commands %q", got)
	}
	e.CloseTransferTunnel("a")
	if n := find(e.State(), "a").tunnelsUp(); n != 0 {
		t.Errorf("%d tunnels still up", n)
	}
}

func TestSettings(t *testing.T) {
	e := setup(t)
	if err := e.SetImageProject(" mine "); err != nil || e.State().Settings.ImageProject != "mine" {
		t.Errorf("image project: %v, %+v", err, e.State().Settings)
	}
	for theme, want := range map[string]string{"dark": "dark", "system": ""} {
		if err := e.SetTheme(theme); err != nil || e.State().Settings.Theme != want {
			t.Errorf("theme %s: %v, %+v", theme, err, e.State().Settings)
		}
	}
	wantError(t, "unknown theme", e.SetTheme("pink"), "pink")
	old := e.State().Settings.DataDir
	_, err := e.PlanDataDir(filepath.Join(old, "inside"))
	wantError(t, "nested directory", err, "inside")

	dir := filepath.Join(t.TempDir(), "data")
	plan := must[DataDirPlan](t)(e.PlanDataDir(dir))
	if plan.From.Dir != old || len(plan.From.VMs) != 2 || plan.To.Dir != dir || len(plan.To.VMs) != 0 || plan.CannotMove != "" {
		t.Errorf("plan %+v", plan)
	}
	// What was there when the user looked is no longer what is there.
	if err := os.MkdirAll(filepath.Join(dir, "projects", "b"), 0o755); err != nil {
		t.Fatal(err)
	}
	id := must[int](t)(e.SetDataDir(dir, false))
	e.Answer(e.question().ID, false)
	if op, st := e.ended(id, nil); op.Status != OpCancelled || st.Settings.DataDir != old {
		t.Errorf("declined: op %+v, in %s", op, st.Settings.DataDir)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	// It is as planned, so there is nothing to ask.
	id = must[int](t)(e.SetDataDir(dir, true))
	op, st := e.ended(id, nil)
	if op.Status != OpDone || st.Settings.DataDir != dir || len(st.VMs) != 2 {
		t.Errorf("op %+v, state %+v", op, st)
	}

	// A VM of the same name in the way.
	if err := os.MkdirAll(filepath.Join(old, "projects", "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	if plan = must[DataDirPlan](t)(e.PlanDataDir("")); plan.To.Dir != old || !strings.Contains(plan.CannotMove, "project: a") {
		t.Errorf("plan %+v", plan)
	}
}

func TestOpenSSH(t *testing.T) {
	e := setup(t)
	var in string
	var args []string
	e.openTerminal = func(id string, cmd *exec.Cmd) error { in, args = id, cmd.Args; return nil }
	if err := e.OpenSSH("a", "kitty"); err != nil || in != "kitty" || !slices.Contains(args, "ssh") || !slices.Contains(args, "a") {
		t.Errorf("%v, in %q, args %q", err, in, args)
	}
	wantError(t, "unknown VM", e.OpenSSH("nope", ""), "no VM named")

	op, _ := e.ended(e.OpenTunnelShell("a", ""))
	if op.Status != OpDone || in != "" || args[0] != "ssh" || !slices.Contains(args, "2222") {
		t.Errorf("op %+v, in %q, args %q", op, in, args)
	}
	// Not "nope": where no terminal is installed, that is what it says.
	wantError(t, "unknown terminal", e.SetTerminal("nope"), "invalid terminal")
	if err := e.SetTerminal("automatic"); err != nil || e.State().Settings.Terminal != "" {
		t.Errorf("%v, %+v", err, e.State().Settings)
	}
}

func TestPortLabelsAreKept(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	want := VMConfig{Name: "labelled", Username: "u", Project: "proj", Image: "i", ImageProject: "p", Region: "r", Zone: "r-a", MachineType: "m",
		BootDiskGB: "20", Ports: "8787:8787,9000:80", PortLabels: "9000:My app"}
	cfg := must[config.Config](t)(want.config(true))
	if err := config.WriteTFVars(filepath.Join(config.ProjectDir(cfg.VMName), "terraform.tfvars"), cfg); err != nil {
		t.Fatal(err)
	}
	saved := must[config.Config](t)(core.LoadVM("labelled"))
	if got := fromConfig(saved); got != want {
		t.Errorf("saved %+v, want %+v", got, want)
	}
	ports := newVM(core.VM{Config: saved, Tunnels: []core.Tunnel{{Local: "9000", Remote: "80"}}}).Ports
	if len(ports) != 2 || ports[0].Label != "" || ports[1].Label != "My app" || !ports[1].Up {
		t.Errorf("ports %+v", ports)
	}
	want.PortLabels = "9000:a\"b"
	if _, err := want.config(false); err == nil {
		t.Error("a label with a quote was taken")
	}
}
