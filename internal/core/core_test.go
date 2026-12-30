package core

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vindhyadatascience/vmup/internal/config"
	"github.com/vindhyadatascience/vmup/internal/gcloud"
)

type fakeGCloud struct {
	Catalog                // panics if used
	mu                     sync.Mutex
	missing, noAuth, noADC bool
	status                 map[string]string // by VM name
	disks                  map[string]gcloud.DiskInfo
	instDisks              map[string][]gcloud.AttachedDisk
	projectErr             map[string]error
	stopErr                map[string]error
	sshErr                 error
	calls                  []string

	boot    map[string]int // size of the boot disk by VM; 20 if not in it
	bootErr error          // from BootDisk

	diskErr error  // from Disk
	fsType  string // on the disks; "" if they are blank
	fsErr   error  // from FilesystemType
	failOn  string // the disk or copy call that fails
}

func (g *fakeGCloud) call(s string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls = append(g.calls, s)
}

func (g *fakeGCloud) Installed() bool              { return !g.missing }
func (g *fakeGCloud) HasAuth(context.Context) bool { return !g.noAuth }
func (g *fakeGCloud) HasADC(context.Context) bool  { return !g.noADC }
func (g *fakeGCloud) InstanceStatus(_ context.Context, cfg config.Config) string {
	if s := g.status[cfg.VMName]; s != "" {
		return s
	}
	return "UNKNOWN"
}
func (g *fakeGCloud) StartInstance(_ context.Context, cfg config.Config) error {
	g.call("start " + cfg.VMName)
	return nil
}
func (g *fakeGCloud) StopInstance(_ context.Context, cfg config.Config) error {
	g.call("stop " + cfg.VMName)
	return g.stopErr[cfg.VMName]
}
func (g *fakeGCloud) WaitForSSH(_ context.Context, cfg config.Config, _ time.Duration, onRetry func(int, time.Duration)) error {
	g.call("ssh " + cfg.VMName)
	onRetry(1, 5*time.Second)
	return g.sshErr
}
func (g *fakeGCloud) Instances(_ context.Context, project string) (map[string]gcloud.InstanceInfo, error) {
	if err := g.projectErr[project]; err != nil {
		return nil, err
	}
	out := map[string]gcloud.InstanceInfo{}
	for name, s := range g.status {
		out[name] = gcloud.InstanceInfo{Status: s, Disks: g.instDisks[name]}
	}
	return out, nil
}
func (g *fakeGCloud) Disks(context.Context, string) (map[string]gcloud.DiskInfo, error) {
	return g.disks, nil
}
func (g *fakeGCloud) BootDisk(_ context.Context, vm config.Config) (string, int, error) {
	if g.bootErr != nil {
		return "", 0, g.bootErr
	}
	if size := g.boot[vm.VMName]; size != 0 {
		return vm.VMName + "-boot", size, nil
	}
	return vm.VMName + "-boot", 20, nil
}
func (g *fakeGCloud) GrowDisk(_ context.Context, vm config.Config, disk string, sizeGB int) error {
	if err := g.do("grow %s %d", disk, sizeGB); err != nil {
		return err
	}
	g.boot = map[string]int{vm.VMName: sizeGB}
	return nil
}
func (g *fakeGCloud) GrowRootFilesystem(_ context.Context, vm config.Config) error {
	return g.do("growfs %s", vm.VMName)
}
func (g *fakeGCloud) HourlyRate(context.Context, config.Config) float64 { return 0.25 }

type fakeTerraform struct {
	calls   []string
	fail    string // the step that fails
	onApply func()

	failWith  error // instead of "boom"
	onDestroy func()
}

func (t *fakeTerraform) InstalledPath() string { return "" }
func (t *fakeTerraform) EnsureInstalled(context.Context) (string, error) {
	return "/bin/terraform", nil
}
func (t *fakeTerraform) Open(dir, _ string, out io.Writer) (Workspace, error) {
	return &fakeWorkspace{t: t, dir: dir, out: out}, nil
}

type fakeWorkspace struct {
	t   *fakeTerraform
	dir string
	out io.Writer
}

func (w *fakeWorkspace) step(s string) error {
	w.t.calls = append(w.t.calls, s+" "+filepath.Base(w.dir))
	_, _ = io.WriteString(w.out, "tf "+s+"\n")
	if s == "apply" && w.t.onApply != nil {
		w.t.onApply()
	}
	if s == "destroy" && w.t.onDestroy != nil {
		w.t.onDestroy()
	}
	if w.t.fail == s && w.t.failWith != nil {
		return w.t.failWith
	}
	if w.t.fail == s {
		return errors.New("boom")
	}
	return nil
}
func (w *fakeWorkspace) Init(context.Context) error                   { return w.step("init") }
func (w *fakeWorkspace) Apply(context.Context) error                  { return w.step("apply") }
func (w *fakeWorkspace) Destroy(context.Context) error                { return w.step("destroy") }
func (w *fakeWorkspace) Import(context.Context, string, string) error { return w.step("import") }

type fakeTunnels struct {
	TunnelManager // panics on anything not faked
	up            map[string]map[string]int
	fail          map[string]error // by local port
	stopped       []string
}

func (t *fakeTunnels) Refresh() {}
func (t *fakeTunnels) StartTunnel(cfg config.Config, pp config.PortPair) error {
	if err := t.fail[pp.Local]; err != nil {
		return err
	}
	key := pp.Local + ":" + pp.Remote
	if t.up[cfg.VMName][key] != 0 {
		return errors.New("already tunneled")
	}
	if t.up[cfg.VMName] == nil {
		t.up[cfg.VMName] = map[string]int{}
	}
	t.up[cfg.VMName][key] = 42
	return nil
}
func (t *fakeTunnels) StopTunnel(vm string, pp config.PortPair) {
	delete(t.up[vm], pp.Local+":"+pp.Remote)
}
func (t *fakeTunnels) StopAll(vm string) {
	t.stopped = append(t.stopped, vm)
	delete(t.up, vm)
}
func (t *fakeTunnels) ActivePIDsForVM(vm string) map[string]int { return t.up[vm] }

type env struct {
	*Core
	g   *fakeGCloud
	tf  *fakeTerraform
	tun *fakeTunnels
	log []string
}

// setup returns a Core over fakes, with a data directory of its own and a
// Confirm that says yes.
func setup(t *testing.T) *env {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	e := &env{
		g:   &fakeGCloud{status: map[string]string{}},
		tf:  &fakeTerraform{},
		tun: &fakeTunnels{up: map[string]map[string]int{}},
	}
	e.Core = &Core{GCloud: e.g, Terraform: e.tf, Tunnels: e.tun, FrontEnd: "test"}
	e.Events = func(ev Event) { e.log = append(e.log, ev.String()) }
	e.Confirm = func(Question) bool { return true }
	return e
}

func testConfig(name string) config.Config {
	return config.Config{
		Username: "ann", UserDomain: "example.com", Password: "pw", Timestamp: "ts",
		ProjectID: "proj", VMName: name, Image: "debian", ImageProject: "debian-cloud",
		Region: "us-central1", Zone: "us-central1-a", MachineType: "e2-small",
		BootDiskSize: "20", PortMapping: "8787:8787,8888:80",
	}
}

func addVM(t *testing.T, cfg config.Config) {
	t.Helper()
	if err := config.WriteTFVars(tfvarsPath(cfg.VMName), cfg); err != nil {
		t.Fatal(err)
	}
}

func wantAs[T error](t *testing.T, err error) T {
	t.Helper()
	var target T
	if !errors.As(err, &target) {
		t.Fatalf("got error %v (%T), want %T", err, err, target)
	}
	return target
}

func wantEqual(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s:\n got %q\nwant %q", what, got, want)
	}
}

func noErr(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

var bg = context.Background()

func TestPreflight(t *testing.T) {
	e := setup(t)
	r, err := e.Preflight(bg)
	noErr(t, err)
	noErr(t, r.Err())

	e.g.noADC = true
	r, _ = e.Preflight(bg)
	if a := wantAs[*AuthError](t, r.Err()); a.Kind != AuthADC {
		t.Errorf("kind = %s", a.Kind)
	}
	e.g.missing = true
	r, _ = e.Preflight(bg)
	wantAs[*NotInstalledError](t, r.Err())
	wantAs[*NotInstalledError](t, e.CheckGCloud())
}

func TestListVMs(t *testing.T) {
	e := setup(t)
	addVM(t, testConfig("a"))
	other := testConfig("b")
	other.ProjectID = "denied"
	addVM(t, other)
	noErr(t, config.WriteDiskTFVars(filepath.Join(config.DiskDir("data"), "terraform.tfvars"),
		config.DiskConfig{Name: "data", ProjectID: "proj", SizeGB: "10"}))
	e.g.status["a"] = "RUNNING"
	e.g.projectErr = map[string]error{"denied": errors.New("403")}
	e.g.disks = map[string]gcloud.DiskInfo{"data": {Users: []string{"a"}, SizeGB: "50"}}
	e.g.instDisks = map[string][]gcloud.AttachedDisk{"a": {{DiskName: "data", Mode: "READ_ONLY"}}}
	e.tun.up["a"] = map[string]int{"8787:8787": 7, "2222:22": 8}

	vms, err := e.ListVMs(bg)
	noErr(t, err)
	if len(vms) != 2 {
		t.Fatalf("got %d VMs", len(vms))
	}
	a, b := vms[0], vms[1]
	if a.Status != "RUNNING" || a.StatusErr != nil || len(a.Disks) != 1 || a.Disks[0].SizeGB != "50" || a.Disks[0].Mode != "ro" {
		t.Errorf("a = %+v", a)
	}
	wantEqual(t, "tunnels", a.Tunnels, []Tunnel{{"a", "2222", "22", 8}, {"a", "8787", "8787", 7}})
	if b.Status != "UNKNOWN" || b.StatusErr == nil {
		t.Errorf("b = %+v", b)
	}

	one, err := e.VMStatus(bg, "a")
	noErr(t, err)
	wantEqual(t, "VMStatus", one, a)
	_, err = e.VMStatus(bg, "nope")
	wantAs[*NotFoundError](t, err)
}

func TestCreate(t *testing.T) {
	e := setup(t)
	e.g.status["a"] = "RUNNING"
	e.tun.fail = map[string]error{"8888": errors.New("port in use")}
	var asked Question
	e.Confirm = func(q Question) bool { asked = q; return true }

	res, err := e.ApplyVM(bg, testConfig("a"))
	noErr(t, err)
	if asked.Action != ActionCreate || !asked.Plan.Create {
		t.Errorf("asked %+v", asked)
	}
	if !res.Created || res.Status != "RUNNING" || len(res.Tunnels) != 2 || res.Tunnels[0].PID != 42 || res.Tunnels[1].Err == nil {
		t.Errorf("result %+v", res)
	}
	wantEqual(t, "terraform", e.tf.calls, []string{"init a", "apply a"})
	saved, err := LoadVM("a")
	noErr(t, err)
	wantEqual(t, "saved", saved, testConfig("a"))
	if _, err := os.Stat(filepath.Join(config.ProjectDir("a"), "main.tf")); err != nil {
		t.Error(err)
	}
	// The TUI shows these lines as they are.
	wantEqual(t, "log", e.log, []string{
		"Checking GCP authentication...",
		"GCP authentication verified.",
		"Checking Terraform installation...",
		"Terraform: /bin/terraform",
		"Running terraform init...",
		"tf init",
		"Running terraform apply...",
		"tf apply",
		"Waiting for SSH to become available...",
		"  SSH not ready yet (attempt 1, 5s elapsed), retrying...",
		"Starting SSH tunnels...",
		"Tunnel 8787:8787 started",
		"Warning: tunnel 8888:80 failed: port in use",
	})
}

func TestCreateSSHNotReady(t *testing.T) {
	e := setup(t)
	e.g.status["a"] = "RUNNING"
	e.g.sshErr = errors.New("timed out")
	res, err := e.ApplyVM(bg, testConfig("a"))
	noErr(t, err)
	if len(res.Tunnels) != 2 || !slices.Contains(e.log, "Warning: SSH readiness check failed: timed out") {
		t.Errorf("tunnels %v, log %q", res.Tunnels, e.log)
	}
}

func TestCreateRejectsBadConfig(t *testing.T) {
	e := setup(t)
	for name, edit := range map[string]func(*config.Config){
		"traversal":    func(c *config.Config) { c.VMName = "../x" },
		"flag as name": func(c *config.Config) { c.VMName = "--help" },
		"no zone":      func(c *config.Config) { c.Zone = "" },
		"injection":    func(c *config.Config) { c.Username = "a\"\nzone=\"b" },
	} {
		cfg := testConfig("a")
		edit(&cfg)
		_, err := e.ApplyVM(bg, cfg)
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		wantAs[*InvalidConfigError](t, err)
	}
	if len(e.tf.calls) != 0 {
		t.Errorf("terraform ran: %q", e.tf.calls)
	}
}

func TestUpdate(t *testing.T) {
	e := setup(t)
	addVM(t, testConfig("a"))
	cfg := testConfig("a")
	cfg.MachineType, cfg.Timestamp, cfg.Password = "e2-medium", "", ""

	plan, err := e.PlanVM(bg, cfg)
	noErr(t, err)
	if plan.Create || plan.Replaces() || plan.HourlyUSD != 0.25 {
		t.Errorf("plan %+v", plan)
	}
	wantEqual(t, "changes", plan.Changes, []Change{{Field: "machine type", From: "e2-small", To: "e2-medium"}})

	res, err := e.ApplyVM(bg, cfg)
	noErr(t, err)
	if res.Created || res.Config.Timestamp != "ts" || res.Config.Password != "pw" {
		t.Errorf("result %+v", res)
	}
	wantEqual(t, "stopped tunnels", e.tun.stopped, []string{"a"})

	cfg.Zone = "us-central1-b"
	if plan, _ = e.PlanVM(bg, cfg); !plan.Replaces() {
		t.Error("a new zone should replace the VM")
	}
}

// kept reports whether terraform is told not to destroy the VM.
func kept(name string) bool {
	_, err := os.Stat(filepath.Join(config.ProjectDir(name), keepVMFile))
	return err == nil
}

func TestGrowBootDisk(t *testing.T) {
	e := setup(t)
	addVM(t, testConfig("a"))
	e.g.status["a"] = "RUNNING"
	cfg := testConfig("a")
	cfg.BootDiskSize = "50"

	var asked Question
	e.Confirm = func(q Question) bool { asked = q; return true }
	guarded := false
	e.tf.onApply = func() {
		guarded = kept("a")
		// The size has to be right before terraform looks.
		wantEqual(t, "gcloud before terraform", e.g.calls, []string{"grow a-boot 50"})
	}
	_, err := e.ApplyVM(bg, cfg)
	noErr(t, err)
	if asked.Plan.Replaces() || strings.Contains(asked.Text, "destroy") {
		t.Errorf("asked %q about %+v", asked.Text, asked.Plan)
	}
	wantEqual(t, "changes", asked.Plan.Changes, []Change{{Field: "boot disk size", From: "20", To: "50"}})
	wantEqual(t, "gcloud", e.g.calls, []string{"grow a-boot 50", "ssh a", "growfs a"})
	if !guarded || kept("a") {
		t.Errorf("terraform was kept from destroying the VM: %v during the update, %v after it", guarded, kept("a"))
	}
	saved, _ := LoadVM("a")
	wantEqual(t, "saved size", saved.BootDiskSize, "50")

	// A filesystem that did not grow is no reason to fail.
	e.tf.onApply = nil
	e.g.failOn, cfg.BootDiskSize = "growfs a", "60"
	_, err = e.ApplyVM(bg, cfg)
	noErr(t, err)
	if !slices.Contains(e.log, growsAtStart) {
		t.Errorf("log %q", e.log)
	}

	// Terraform must not get to replace the VM because the disk did not grow.
	e.tf.calls = nil
	e.g.failOn, cfg.BootDiskSize = "grow a-boot 70", "70"
	if _, err = e.ApplyVM(bg, cfg); err == nil || len(e.tf.calls) != 0 {
		t.Errorf("error %v, terraform %q", err, e.tf.calls)
	}
	if saved, _ := LoadVM("a"); saved.BootDiskSize != "60" {
		t.Errorf("saved %s GB", saved.BootDiskSize)
	}
}

func TestShrinkBootDisk(t *testing.T) {
	e := setup(t)
	addVM(t, testConfig("a"))
	cfg := testConfig("a")
	cfg.BootDiskSize = "10"
	var asked Question
	e.Confirm = func(q Question) bool { asked = q; return false }
	_, err := e.ApplyVM(bg, cfg)
	wantAs[*DeclinedError](t, err)
	if !asked.Plan.Replaces() || !strings.Contains(asked.Text, "destroy and recreate") || len(e.tf.calls) != 0 {
		t.Errorf("asked %q, terraform %q", asked.Text, e.tf.calls)
	}

	e.Confirm = func(Question) bool { return true }
	e.tf.onApply = func() {
		if kept("a") {
			t.Error("terraform may not do what the user agreed to")
		}
	}
	_, err = e.ApplyVM(bg, cfg)
	noErr(t, err)
	wantEqual(t, "gcloud", e.g.calls, []string(nil))

	for _, bad := range []string{"big", "0", "-5", "20.5"} {
		cfg.BootDiskSize = bad
		_, err := e.PlanVM(bg, cfg)
		wantAs[*InvalidConfigError](t, err)
	}
}

// What counts is the size the disk has, not the one vmup saved.
func TestBootDiskChangedElsewhere(t *testing.T) {
	e := setup(t)
	addVM(t, testConfig("a"))
	e.g.boot = map[string]int{"a": 100}

	// Nobody asked for the disk to change.
	cfg := testConfig("a")
	cfg.MachineType = "e2-medium"
	plan, err := e.PlanVM(bg, cfg)
	noErr(t, err)
	wantEqual(t, "changes", plan.Changes, []Change{{Field: "machine type", From: "e2-small", To: "e2-medium"}})
	res, err := e.ApplyVM(bg, cfg)
	noErr(t, err)
	wantEqual(t, "size", res.Config.BootDiskSize, "100")

	// More than what was saved, less than there is.
	addVM(t, testConfig("a"))
	cfg.BootDiskSize = "50"
	plan, err = e.PlanVM(bg, cfg)
	noErr(t, err)
	if !plan.Replaces() {
		t.Errorf("plan %+v", plan)
	}

	// Not known when the user is asked, and then not what the user agreed to.
	e.g.bootErr = errors.New("offline")
	e.Confirm = func(q Question) bool {
		if q.Plan.Replaces() {
			t.Errorf("plan %+v", q.Plan)
		}
		e.g.bootErr = nil
		return true
	}
	e.tf.calls = nil
	if _, err = e.ApplyVM(bg, cfg); err == nil || !strings.Contains(err.Error(), "try again") {
		t.Errorf("error %v", err)
	}
	// Still not known.
	e.g.bootErr = errors.New("offline")
	e.Confirm = func(Question) bool { return true }
	if _, err = e.ApplyVM(bg, cfg); err == nil || !strings.Contains(err.Error(), "offline") {
		t.Errorf("error %v", err)
	}
	wantEqual(t, "terraform", e.tf.calls, []string(nil))

	// There is nothing to replace if the VM is gone.
	e.g.bootErr = gcloud.ErrInstanceNotFound
	cfg.BootDiskSize, cfg.Zone = "10", "us-central1-b"
	plan, err = e.PlanVM(bg, cfg)
	noErr(t, err)
	if plan.Replaces() || len(plan.Changes) != 3 {
		t.Errorf("plan %+v", plan)
	}
}

func TestTerraformKeptFromReplacing(t *testing.T) {
	e := setup(t)
	addVM(t, testConfig("a"))
	e.tf.fail, e.tf.failWith = "apply", errors.New("Resource has lifecycle.prevent_destroy set")
	_, err := e.ApplyVM(bg, testConfig("a"))
	wantAs[*TerraformError](t, err)
	if !strings.Contains(err.Error(), "the VM is kept") {
		t.Errorf("error %v", err)
	}

	// Left by a vmup that was killed.
	e.tf.fail = ""
	noErr(t, os.WriteFile(filepath.Join(config.ProjectDir("a"), keepVMFile), nil, 0o644))
	e.tf.onDestroy = func() {
		if kept("a") {
			t.Error("the VM cannot be destroyed")
		}
	}
	noErr(t, e.DestroyVM(bg, "a"))
}

// A new VM follows the setting, an existing one keeps what it was made with.
func TestTailscaleSecret(t *testing.T) {
	e := setup(t)
	const secret = "projects/p/secrets/tailscale"
	noErr(t, config.SaveSettings(config.Settings{}))
	addVM(t, testConfig("old"))
	noErr(t, SetTailscaleSecret(" "+secret+" "))

	for name, want := range map[string]string{"old": "", "new": secret} {
		res, err := e.ApplyVM(bg, testConfig(name))
		noErr(t, err)
		wantEqual(t, name, res.Config.TailscaleSecret, want)
	}
	noErr(t, SetTailscaleSecret(""))
	_, err := e.ApplyVM(bg, testConfig("new"))
	noErr(t, err)
	saved, err := LoadVM("new")
	noErr(t, err)
	wantEqual(t, "after an update", saved.TailscaleSecret, secret)

	for _, bad := range []string{"tailscale", "projects/p/secrets/a b", "projects/p/secrets/$(x)", "projects/p/secrets/s/versions/1"} {
		wantAs[*InvalidConfigError](t, SetTailscaleSecret(bad))
	}
}

func TestStart(t *testing.T) {
	e := setup(t)
	addVM(t, testConfig("a"))
	e.g.status["a"] = "TERMINATED"

	_, err := e.StartTunnels(bg, "a")
	if nr := wantAs[*NotRunningError](t, err); nr.Status != "TERMINATED" {
		t.Errorf("status %s", nr.Status)
	}

	res, err := e.StartVM(bg, "a")
	noErr(t, err)
	wantEqual(t, "gcloud", e.g.calls, []string{"start a", "ssh a"})
	if res.AlreadyRunning || len(res.Tunnels) != 2 {
		t.Errorf("result %+v", res)
	}

	e.g.status["a"] = "RUNNING"
	res, err = e.StartVM(bg, "a")
	noErr(t, err)
	if !res.AlreadyRunning || !res.Tunnels[0].AlreadyUp || res.Tunnels[0].Err != nil {
		t.Errorf("result %+v", res)
	}

	e.g.sshErr = errors.New("timed out")
	_, err = e.StartVM(bg, "a")
	wantAs[*SSHError](t, err)
	wantEqual(t, "text", err.Error(), "SSH not available: timed out")
}

func TestTunnels(t *testing.T) {
	e := setup(t)
	addVM(t, testConfig("a"))
	e.g.status["a"] = "RUNNING"
	_, err := e.StartTunnels(bg, "a")
	noErr(t, err)
	list, err := e.ListTunnels(bg)
	noErr(t, err)
	if len(list) != 2 || list[1].URL() != "http://localhost:8888" {
		t.Errorf("list %+v", list)
	}
	noErr(t, e.StopTunnels(bg, "a"))
	if list, _ = e.ListTunnels(bg); len(list) != 0 {
		t.Errorf("still up: %+v", list)
	}
	wantAs[*NotFoundError](t, e.StopTunnels(bg, ".*"))
}

func TestOneTunnel(t *testing.T) {
	e := setup(t)
	addVM(t, testConfig("a"))
	_, err := e.StartTunnel(bg, "a", "8888")
	wantAs[*NotRunningError](t, err)
	e.g.status["a"] = "RUNNING"
	open := func(want ...string) {
		t.Helper()
		var got []string
		for _, tun := range e.VMTunnels("a") {
			got = append(got, tun.Local)
		}
		wantEqual(t, "tunnels", got, want)
	}
	_, err = e.StartTunnel(bg, "a", "8888")
	noErr(t, err)
	open("8888")
	if _, err := e.StartTunnel(bg, "a", "1"); err == nil {
		t.Error("opened a tunnel that is not configured")
	}
	_, err = e.StartTunnels(bg, "a")
	noErr(t, err)
	noErr(t, e.StopTunnel(bg, "a", "8888"))
	open("8787")
	wantAs[*NotFoundError](t, e.StopTunnel(bg, ".*", "8787"))
}

func TestStop(t *testing.T) {
	e := setup(t)
	addVM(t, testConfig("a"))
	noErr(t, e.StopVM(bg, "a"))
	wantEqual(t, "gcloud", e.g.calls, []string{"stop a"})
	wantEqual(t, "tunnels", e.tun.stopped, []string{"a"})
	wantAs[*NotFoundError](t, e.StopVM(bg, "b"))
}

func TestStopAll(t *testing.T) {
	e := setup(t)
	for _, name := range []string{"a", "b", "c"} {
		addVM(t, testConfig(name))
	}
	d := testConfig("d")
	d.ProjectID = "denied"
	addVM(t, d)
	e.g.status = map[string]string{"a": "RUNNING", "b": "TERMINATED", "c": "RUNNING"}
	e.g.stopErr = map[string]error{"a": errors.New("no")}
	e.g.projectErr = map[string]error{"denied": errors.New("403")}

	res, err := e.StopAll(bg)
	noErr(t, err)
	wantEqual(t, "gcloud", e.g.calls, []string{"stop a", "stop c"})
	wantEqual(t, "tunnels", e.tun.stopped, []string{"a", "b", "c", "d"})
	if len(res) != 4 || res[0].Err == nil || res[1].Stopped || !res[2].Stopped || res[3].Err == nil {
		t.Errorf("results %+v", res)
	}
}

func TestDestroy(t *testing.T) {
	e := setup(t)
	addVM(t, testConfig("a"))
	noErr(t, e.DestroyVM(bg, "a"))
	wantEqual(t, "terraform", e.tf.calls, []string{"init a", "destroy a"})
	_, err := LoadVM("a")
	wantAs[*NotFoundError](t, err)
	for _, name := range []string{"a", "", "..", "../projects/a"} {
		wantAs[*NotFoundError](t, e.DestroyVM(bg, name))
	}
}

func TestDestroyFailureKeepsVM(t *testing.T) {
	e := setup(t)
	addVM(t, testConfig("a"))
	e.tf.fail = "destroy"
	err := e.DestroyVM(bg, "a")
	wantAs[*TerraformError](t, err)
	wantEqual(t, "text", err.Error(), "terraform destroy: boom")
	_, err = LoadVM("a")
	noErr(t, err)
}

// With nobody to ask, nothing costly or destructive may happen.
func TestNilConfirmRefuses(t *testing.T) {
	e := setup(t)
	e.Confirm = nil
	addVM(t, testConfig("a"))
	e.g.status["a"] = "RUNNING"

	wantAs[*DeclinedError](t, e.DestroyVM(bg, "a"))
	_, err := e.ApplyVM(bg, testConfig("a"))
	wantAs[*DeclinedError](t, err)
	_, err = e.ApplyVM(bg, testConfig("new"))
	wantAs[*DeclinedError](t, err)
	_, err = e.StopAll(bg)
	wantAs[*DeclinedError](t, err)

	if len(e.tf.calls)+len(e.g.calls)+len(e.tun.stopped) != 0 {
		t.Errorf("did %q %q %q", e.tf.calls, e.g.calls, e.tun.stopped)
	}
	_, err = LoadVM("a")
	noErr(t, err)
	_, err = LoadVM("new")
	wantAs[*NotFoundError](t, err)
}

func TestAuthNeeded(t *testing.T) {
	e := setup(t)
	addVM(t, testConfig("a"))
	e.g.noAuth = true
	if a := wantAs[*AuthError](t, e.DestroyVM(bg, "a")); a.Kind != AuthLogin {
		t.Errorf("kind %s", a.Kind)
	}
	e.g.noAuth, e.g.noADC = false, true
	_, err := e.ApplyVM(bg, testConfig("new"))
	if a := wantAs[*AuthError](t, err); a.Kind != AuthADC {
		t.Errorf("kind %s", a.Kind)
	}
	if len(e.tf.calls) != 0 {
		t.Errorf("terraform ran: %q", e.tf.calls)
	}
	// Nothing was written, and the lock is free to try again after logging in.
	e.g.noADC = false
	res, err := e.ApplyVM(bg, testConfig("new"))
	noErr(t, err)
	if !res.Created {
		t.Error("the failed attempt left a VM behind")
	}
}

func TestBusy(t *testing.T) {
	e := setup(t)
	addVM(t, testConfig("a"))
	other := &Core{GCloud: e.g, Terraform: e.tf, Tunnels: e.tun, Confirm: e.Confirm}
	var during, elsewhere error
	e.tf.onApply = func() {
		during = other.DestroyVM(bg, "a")
		var unlock func()
		if unlock, elsewhere = other.lockVM("b", "x"); elsewhere == nil {
			unlock()
		}
	}
	_, err := e.ApplyVM(bg, testConfig("a"))
	noErr(t, err)
	busy := wantAs[*BusyError](t, during)
	if busy.Holder.PID != os.Getpid() || busy.Holder.FrontEnd != "test" || busy.Holder.Action != "update" {
		t.Errorf("holder %+v", busy.Holder)
	}
	noErr(t, elsewhere) // another VM is not affected
	noErr(t, other.DestroyVM(bg, "a"))
}

// A lock held by another process blocks this one, and dies with its holder.
func TestLockAcrossProcesses(t *testing.T) {
	if os.Getenv("VMUP_TEST_HOLD_LOCK") != "" {
		if _, err := (&Core{FrontEnd: "cli"}).lockVM("a", "create"); err != nil {
			os.Exit(1)
		}
		os.Stdout.WriteString("locked\n")
		time.Sleep(time.Minute)
		return
	}
	e := setup(t)
	cmd := exec.Command(os.Args[0], "-test.run=^TestLockAcrossProcesses$")
	cmd.Env = append(os.Environ(), "VMUP_TEST_HOLD_LOCK=1")
	out, err := cmd.StdoutPipe()
	noErr(t, err)
	noErr(t, cmd.Start())
	defer cmd.Process.Kill()
	line := make([]byte, 7)
	_, err = io.ReadFull(out, line)
	noErr(t, err)

	_, err = e.ApplyVM(bg, testConfig("a"))
	busy := wantAs[*BusyError](t, err)
	if busy.Holder.PID != cmd.Process.Pid || !strings.Contains(err.Error(), "vmup cli") {
		t.Errorf("error %v", err)
	}

	noErr(t, cmd.Process.Kill())
	_ = cmd.Wait()
	_, err = e.ApplyVM(bg, testConfig("a"))
	noErr(t, err)
}

func TestCancelled(t *testing.T) {
	e := setup(t)
	ctx, cancel := context.WithCancel(bg)
	e.tf.onApply = cancel
	_, err := e.ApplyVM(ctx, testConfig("a"))
	if !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
}

func TestLineWriter(t *testing.T) {
	var got []Output
	w := NewLineWriter(func(line string, replace bool) { got = append(got, Output{Line: line, Replace: replace}) })
	_, _ = io.WriteString(w, "one\ntw")
	_, _ = io.WriteString(w, "o\r\n10%\r20%\rend")
	w.Flush()
	wantEqual(t, "lines", got, []Output{
		{Line: "one"}, {Line: "two"}, {Line: "10%", Replace: true}, {Line: "20%", Replace: true}, {Line: "end"},
	})
}

// Front ends without a terminal link this package.
func TestNoTerminalImports(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Skip("go list:", err)
	}
	if strings.Contains(string(out), "charmbracelet") {
		t.Error("internal/core depends on a terminal UI library")
	}
}

func TestCheckPortLabels(t *testing.T) {
	for labels, ok := range map[string]bool{
		"": true, "8787:RStudio": true, "8787:RStudio,9000:My app (beta)": true,
		"8787": false, "8787:": false, "x:RStudio": false, "1:a:b": false, "1:a\"b": false, "1:${x}": false, "1:%{x}": false, "1:a\\": false, "1:a\nb": false,
		"1:" + strings.Repeat("a", 41): false,
	} {
		if err := CheckPortLabels(labels); (err == nil) != ok {
			t.Errorf("%q: %v", labels, err)
		}
	}
}
