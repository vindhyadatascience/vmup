// Package fakecloud pretends to be Google Cloud, Terraform and the tunnels, so
// that a front end can be tried out and tested, destructive operations
// included, without touching anything real. Everything is kept in memory apart
// from vmup's own files, which go to a home directory made for the purpose.
//
// Creating, starting or attaching something whose name begins with "fail"
// fails, to see what that looks like.
package fakecloud

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/vindhyadatascience/vmup/internal/config"
	"github.com/vindhyadatascience/vmup/internal/core"
	"github.com/vindhyadatascience/vmup/internal/gcloud"
)

// Project is the project everything is in.
const Project = "example-project"

const (
	zone   = "us-central1-a"
	region = "us-central1"
)

// Cloud is the pretend Google Cloud. It implements core.GCloud and
// core.Terraform.
type Cloud struct {
	// Delay is roughly how long an operation takes. Set it before the first.
	Delay time.Duration
	// ReadDelay is how long reading the VMs takes, to see a front end wait for
	// them. Set it before the first.
	ReadDelay time.Duration
	// LoginTime is how long a login takes, as if the user were busy in the
	// browser, and FailLogins how many of the next ones fail. Set them before
	// the first. They have no effect on Windows.
	LoginTime  time.Duration
	FailLogins int
	// NoGCloud is whether the gcloud command line is missing. Set it before the
	// first operation.
	NoGCloud bool
	// Opened, if set, is told of what would open in the browser, on any
	// goroutine. Set it before the first operation.
	Opened func(url string)

	mu     sync.Mutex
	home   string
	logins map[core.AuthKind]bool
	vms    map[key]*instance
	disks  map[key]*disk
}

// key names a VM or disk.
type key struct{ project, name string }

type instance struct {
	status string
	zone   string
	bootGB int
}

type disk struct {
	zone, kind, sizeGB string
	users              map[string]string // the mode it is attached in, by VM
	filesystem         string            // "" if blank
}

// New returns a Core over a Cloud with a few VMs and disks. It makes home the
// home directory of this process, so that the real ~/.vmup is neither read nor
// written, and has to be called before anything reads vmup's settings.
func New(home, frontEnd string) (*core.Core, *Cloud, error) {
	c, cloud, err := NewEmpty(home, frontEnd)
	if err == nil {
		err = cloud.seed()
	}
	if err == nil {
		err = c.Tunnels.StartTunnel(config.Config{VMName: "analysis"}, config.PortPair{Local: "8787", Remote: "8787"})
	}
	if err != nil {
		return nil, nil, err
	}
	return c, cloud, nil
}

// NewEmpty is New without the VMs and disks.
func NewEmpty(home, frontEnd string) (*core.Core, *Cloud, error) {
	home = config.CanonicalPath(home)
	for _, name := range []string{"HOME", "USERPROFILE"} {
		if err := os.Setenv(name, home); err != nil {
			return nil, nil, err
		}
	}
	if dir := config.DataDir(); dir != filepath.Join(home, ".vmup") {
		return nil, nil, fmt.Errorf("the data directory is %s, not in %s: refusing to pretend there", dir, home)
	}
	c := &Cloud{
		Delay:  time.Second,
		home:   home,
		logins: map[core.AuthKind]bool{core.AuthLogin: true, core.AuthADC: true},
		vms:    map[key]*instance{},
		disks:  map[key]*disk{},
	}
	t := &tunnels{up: map[string]map[string]int{}, nextPID: 1000}
	return &core.Core{
		GCloud:     c,
		Terraform:  c,
		Tunnels:    t,
		FrontEnd:   frontEnd,
		DataRoot:   home,
		SSHTimeout: core.DefaultSSHTimeout,
	}, c, nil
}

func (c *Cloud) seed() error {
	for _, vm := range []struct{ name, machine, ports, status string }{
		{"analysis", "e2-highmem-4", "8787:8787,8888:8888", "RUNNING"},
		{"training", "n2-standard-8", "6006:6006", "TERMINATED"},
		{"fail-to-start", "e2-standard-2", "8080:80", "TERMINATED"},
	} {
		if err := c.AddVM(vm.name, vm.machine, vm.ports, vm.status); err != nil {
			return err
		}
	}
	for _, d := range []config.DiskConfig{
		{Name: "datasets", DiskType: "pd-balanced", SizeGB: "200", Formatted: "true"},
		{Name: "scratch", DiskType: "pd-ssd", SizeGB: "50"},
	} {
		if err := c.AddDisk(d, nil); err != nil {
			return err
		}
	}
	c.disks[key{Project, "datasets"}].users["analysis"] = "rw"
	// Not managed by vmup yet: there to be imported.
	c.disks[key{Project, "unmanaged"}] = &disk{zone: zone, kind: "pd-standard", sizeGB: "100",
		users: map[string]string{}, filesystem: "ext4"}
	return nil
}

// AddVM adds a VM with that status, as Compute Engine calls it.
func (c *Cloud) AddVM(name, machine, ports, status string) error {
	err := config.WriteTFVars(filepath.Join(config.ProjectDir(name), "terraform.tfvars"), config.Config{
		VMName: name, ProjectID: Project, Region: region, Zone: zone, MachineType: machine, PortMapping: ports,
		Username: "demo", UserDomain: "example.com", Password: "not-a-secret", Timestamp: "20260101000000",
		Image: "debian-12", ImageProject: "debian-cloud", BootDiskSize: "20",
	})
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.vms[key{Project, name}] = &instance{status: status, zone: zone, bootGB: 20}
	return nil
}

// AddDisk adds a disk that vmup manages, attached to users, which are modes by VM.
// It is where the VMs are unless d says otherwise.
func (c *Cloud) AddDisk(d config.DiskConfig, users map[string]string) error {
	d.ProjectID, d.Zone = cmp.Or(d.ProjectID, Project), cmp.Or(d.Zone, zone)
	if err := config.WriteDiskTFVars(filepath.Join(config.DiskDir(d.Name), "terraform.tfvars"), d); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	on := map[string]string{}
	maps.Copy(on, users)
	fs := ""
	if d.Formatted == "true" {
		fs = "ext4"
	}
	c.disks[key{d.ProjectID, d.Name}] = &disk{zone: d.Zone, kind: d.DiskType, sizeGB: d.SizeGB, users: on, filesystem: fs}
	return nil
}

// SetLogin says whether the user has that login.
func (c *Cloud) SetLogin(kind core.AuthKind, yes bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !yes {
		_ = os.Remove(c.loginFile(kind))
	}
	c.logins[kind] = yes
}

func (c *Cloud) hasLogin(kind core.AuthKind) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.logins[kind] { // a login that takes time leaves a file when it is done
		_, err := os.Stat(c.loginFile(kind))
		c.logins[kind] = err == nil
	}
	return c.logins[kind]
}

func (c *Cloud) loginFile(kind core.AuthKind) string {
	return filepath.Join(c.home, ".logged-in-"+string(kind))
}

// wait takes part of Delay, or until ctx is done.
func (c *Cloud) wait(ctx context.Context, part float64) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(time.Duration(float64(c.Delay) * part)):
		return ctx.Err()
	}
}

func failure(name string) error {
	if strings.HasPrefix(name, "fail") {
		return fmt.Errorf("pretending to fail, because the name %q begins with \"fail\"", name)
	}
	return nil
}

func (c *Cloud) Installed() bool                { return !c.NoGCloud }
func (c *Cloud) HasAuth(_ context.Context) bool { return c.hasLogin(core.AuthLogin) }
func (c *Cloud) HasADC(_ context.Context) bool  { return c.hasLogin(core.AuthADC) }

func (c *Cloud) InstanceStatus(_ context.Context, cfg config.Config) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if vm := c.vms[key{cfg.ProjectID, cfg.VMName}]; vm != nil && vm.zone == cfg.Zone {
		return vm.status
	}
	return "UNKNOWN"
}

func (c *Cloud) StartInstance(ctx context.Context, cfg config.Config) error {
	if err := failure(cfg.VMName); err != nil {
		return err
	}
	return c.changeStatus(ctx, cfg, "STAGING", "RUNNING")
}

func (c *Cloud) StopInstance(ctx context.Context, cfg config.Config) error {
	return c.changeStatus(ctx, cfg, "STOPPING", "TERMINATED")
}

// changeStatus ends up at the status to even if ctx is done meanwhile, as the
// real thing does.
func (c *Cloud) changeStatus(ctx context.Context, cfg config.Config, through, to string) error {
	set := func(status string) bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		vm := c.vms[key{cfg.ProjectID, cfg.VMName}]
		if vm != nil {
			vm.status = status
		}
		return vm != nil
	}
	if !set(through) {
		return fmt.Errorf("instance %s was not found", cfg.VMName)
	}
	err := c.wait(ctx, 1)
	set(to)
	return err
}

func (c *Cloud) WaitForSSH(ctx context.Context, cfg config.Config, _ time.Duration, onRetry func(int, time.Duration)) error {
	if err := c.wait(ctx, 0.5); err != nil {
		return err
	}
	if s := c.InstanceStatus(ctx, cfg); s != "RUNNING" {
		return fmt.Errorf("instance %s is %s", cfg.VMName, s)
	}
	if onRetry != nil {
		onRetry(1, 5*time.Second)
	}
	return c.wait(ctx, 0.5)
}

func (c *Cloud) Instances(ctx context.Context, project string) (map[string]gcloud.InstanceInfo, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(c.ReadDelay):
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	out := map[string]gcloud.InstanceInfo{}
	for k, vm := range c.vms {
		if k.project != project {
			continue
		}
		info := gcloud.InstanceInfo{Status: vm.status}
		for dk, d := range c.disks {
			if mode, ok := d.users[k.name]; ok && dk.project == project {
				info.Disks = append(info.Disks, gcloud.AttachedDisk{DiskName: dk.name, Mode: map[string]string{"rw": "READ_WRITE", "ro": "READ_ONLY"}[mode]})
			}
		}
		out[k.name] = info
	}
	return out, nil
}

func (d *disk) info() gcloud.DiskInfo {
	return gcloud.DiskInfo{Status: "READY", Users: slices.Sorted(maps.Keys(d.users)), SizeGB: d.sizeGB, DiskType: d.kind}
}

func (c *Cloud) Disks(_ context.Context, project string) (map[string]gcloud.DiskInfo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := map[string]gcloud.DiskInfo{}
	for k, d := range c.disks {
		if k.project == project {
			out[k.name] = d.info()
		}
	}
	return out, nil
}

func (c *Cloud) Disk(_ context.Context, cfg config.DiskConfig) (gcloud.DiskInfo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	d := c.disks[key{cfg.ProjectID, cfg.Name}]
	if d == nil || d.zone != cfg.Zone {
		return gcloud.DiskInfo{}, fmt.Errorf("%w: %s", gcloud.ErrDiskNotFound, cfg.Name)
	}
	return d.info(), nil
}

func (c *Cloud) AttachDisk(ctx context.Context, vm config.Config, name, mode string) error {
	if err := firstErr(c.wait(ctx, 0.5), failure(name)); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	d := c.disks[key{vm.ProjectID, name}]
	if d == nil {
		return fmt.Errorf("%w: %s", gcloud.ErrDiskNotFound, name)
	}
	for user, used := range d.users {
		if user == vm.VMName || mode == "rw" || used == "rw" {
			return fmt.Errorf("disk %s is already attached to %s", name, user)
		}
	}
	d.users[vm.VMName] = mode
	return nil
}

func (c *Cloud) DetachDisk(ctx context.Context, vm config.Config, name string) error {
	if err := c.wait(ctx, 0.5); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	d := c.disks[key{vm.ProjectID, name}]
	if d == nil || d.users[vm.VMName] == "" {
		return fmt.Errorf("disk %s is not attached to %s", name, vm.VMName)
	}
	delete(d.users, vm.VMName)
	return nil
}

// BootDisk returns a VM's boot disk, which is not among the disks.
func (c *Cloud) BootDisk(_ context.Context, vm config.Config) (string, int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	i := c.vms[key{vm.ProjectID, vm.VMName}]
	if i == nil || i.zone != vm.Zone {
		return "", 0, fmt.Errorf("%w: %s", gcloud.ErrInstanceNotFound, vm.VMName)
	}
	return vm.VMName, i.bootGB, nil
}

// GrowDisk grows boot disks, which are named after their VMs.
func (c *Cloud) GrowDisk(ctx context.Context, vm config.Config, name string, sizeGB int) error {
	if err := c.wait(ctx, 0.5); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	i := c.vms[key{vm.ProjectID, name}]
	if i == nil {
		return fmt.Errorf("%w: %s", gcloud.ErrDiskNotFound, name)
	}
	if sizeGB < i.bootGB {
		return fmt.Errorf("disk %s cannot shrink", name)
	}
	i.bootGB = sizeGB
	return nil
}

func (c *Cloud) GrowRootFilesystem(ctx context.Context, _ config.Config) error {
	return c.wait(ctx, 0.2)
}

const devicePrefix = "/dev/disk/by-id/google-"

func (c *Cloud) FindDiskDevice(ctx context.Context, _ config.Config, name string, _ func(int)) (string, error) {
	return devicePrefix + name, c.wait(ctx, 0.2)
}

func (c *Cloud) FilesystemType(_ context.Context, vm config.Config, device string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	d := c.disks[key{vm.ProjectID, strings.TrimPrefix(device, devicePrefix)}]
	if d == nil {
		return "", errors.New("no such device")
	}
	return d.filesystem, nil
}

func (c *Cloud) FormatDisk(ctx context.Context, vm config.Config, device, fsType string) error {
	if err := c.wait(ctx, 1); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	d := c.disks[key{vm.ProjectID, strings.TrimPrefix(device, devicePrefix)}]
	if d == nil {
		return errors.New("no such device")
	}
	d.filesystem = fsType
	return nil
}

func (c *Cloud) MountDisk(ctx context.Context, _ config.Config, _, _, _ string) error {
	return c.wait(ctx, 0.2)
}
func (c *Cloud) UnmountDisk(ctx context.Context, _ config.Config, _ string) error {
	return c.wait(ctx, 0.2)
}
func (c *Cloud) ConfigureFstab(ctx context.Context, _ config.Config, _, _, _, _ string) error {
	return c.wait(ctx, 0.1)
}
func (c *Cloud) SetMountOwnership(ctx context.Context, _ config.Config, _, _ string) error {
	return c.wait(ctx, 0.1)
}

// Copy draws a progress meter as scp does and copies nothing.
func (c *Cloud) Copy(ctx context.Context, vm config.Config, spec core.TransferSpec, out io.Writer) error {
	name := filepath.Base(spec.Local)
	if spec.Direction == core.Download {
		name = filepath.Base(spec.Remote)
	}
	if err := firstErr(failure(name), failure(vm.VMName)); err != nil {
		return err
	}
	if s := c.InstanceStatus(ctx, vm); s != "RUNNING" {
		return fmt.Errorf("instance %s is %s", vm.VMName, s)
	}
	const steps = 20
	for i := range steps + 1 {
		if err := c.wait(ctx, 3.0/steps); err != nil {
			return err
		}
		end := "\r"
		if i == steps {
			end = "\n"
		}
		fmt.Fprintf(out, "%s  %3d%%  %dMB  12.5MB/s  00:%02d%s", name, 100*i/steps, 5*i, steps-i, end)
	}
	return nil
}

func firstErr(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

func (*Cloud) Project(context.Context) string           { return Project }
func (*Cloud) Account(context.Context) (string, string) { return "demo", "example.com" }

func (*Cloud) Zones(context.Context, string) (map[string][]string, error) {
	return map[string][]string{
		region:         {"us-central1-a", "us-central1-b"},
		"europe-west1": {"europe-west1-b", "europe-west1-c"},
	}, nil
}

func (*Cloud) MachineTypes(context.Context, string, string) ([]core.MachineType, error) {
	return append(slices.Clone(core.CommonMachineTypes),
		core.MachineType{Name: "n2-standard-8", GuestCpus: 8, MemoryMB: 32 * 1024},
		core.MachineType{Name: "t2a-standard-4", GuestCpus: 4, MemoryMB: 16 * 1024, Architecture: "ARM64"}), nil
}

func (*Cloud) Rates(context.Context, string) core.Rates {
	return core.Rates{
		"e2":  {VCPURate: 0.022, MemoryRate: 0.003},
		"n2":  {VCPURate: 0.032, MemoryRate: 0.004},
		"t2a": {VCPURate: 0.025, MemoryRate: 0.005},
	}
}

func (*Cloud) Images(_ context.Context, project string) ([]core.Image, error) {
	return []core.Image{{Name: "demo-image-1", Family: "demo-image", Project: project, Architecture: "X86_64"}}, nil
}

func (*Cloud) StandardImages(context.Context) ([]core.Image, error) {
	return []core.Image{
		{Name: "debian-12", Family: "debian-12", Project: "debian-cloud", Architecture: "X86_64"},
		{Name: "debian-12-arm64", Family: "debian-12-arm64", Project: "debian-cloud", Architecture: "ARM64"},
		{Name: "ubuntu-2404", Family: "ubuntu-2404-lts", Project: "ubuntu-os-cloud", Architecture: "X86_64"},
	}, nil
}

func (*Cloud) ImageArch(_ context.Context, _, image string) (string, error) {
	if strings.Contains(image, "arm64") {
		return "ARM64", nil
	}
	return "X86_64", nil
}

func (c *Cloud) HourlyRate(ctx context.Context, cfg config.Config) float64 {
	types, _ := c.MachineTypes(ctx, cfg.ProjectID, cfg.Zone)
	for _, mt := range types {
		if mt.Name == cfg.MachineType {
			return core.HourlyUSD(mt.Name, mt.GuestCpus, float64(mt.MemoryMB)/1024, c.Rates(ctx, cfg.Region))
		}
	}
	return 0
}

func (*Cloud) InstalledPath() string                           { return "terraform" }
func (*Cloud) EnsureInstalled(context.Context) (string, error) { return "terraform", nil }

func (c *Cloud) Open(dir, _ string, out io.Writer) (core.Workspace, error) {
	return &workspace{cloud: c, dir: dir, out: out}, nil
}

// workspace does in the Cloud what terraform would with the variables in dir.
type workspace struct {
	cloud *Cloud
	dir   string
	out   io.Writer
}

func (w *workspace) Init(ctx context.Context) error {
	fmt.Fprintln(w.out, "Terraform has been successfully initialized! (not really)")
	return w.cloud.wait(ctx, 0.5)
}

// load returns the VM or disk dir is for; the other is nil.
func (w *workspace) load() (*config.Config, *config.DiskConfig, error) {
	path := filepath.Join(w.dir, "terraform.tfvars")
	if filepath.Base(filepath.Dir(w.dir)) == "disks" {
		d, err := config.LoadDiskTFVars(path)
		return nil, &d, err
	}
	vm, err := config.LoadTFVars(path)
	return &vm, nil, err
}

func (w *workspace) Apply(ctx context.Context) error {
	vm, d, err := w.load()
	if err != nil {
		return err
	}
	fmt.Fprintln(w.out, "Applying...")
	if err := firstErr(w.cloud.wait(ctx, 2), failure(filepath.Base(w.dir))); err != nil {
		return err
	}
	w.cloud.mu.Lock()
	defer w.cloud.mu.Unlock()
	if vm != nil {
		k := key{vm.ProjectID, vm.VMName}
		bootGB, err := strconv.Atoi(vm.BootDiskSize)
		if err != nil {
			return err
		}
		// Another boot disk size or zone means another VM, as it does to the
		// real thing.
		if old := w.cloud.vms[k]; old == nil || old.bootGB != bootGB || old.zone != vm.Zone {
			if _, err := os.Stat(filepath.Join(w.dir, "keep_vm_override.tf")); err == nil && old != nil {
				return errors.New("Error: Instance cannot be destroyed: it has lifecycle.prevent_destroy set")
			}
			w.cloud.vms[k] = &instance{status: "RUNNING", zone: vm.Zone, bootGB: bootGB}
		}
	} else if old := w.cloud.disks[key{d.ProjectID, d.Name}]; old != nil {
		old.sizeGB = d.SizeGB
	} else {
		w.cloud.disks[key{d.ProjectID, d.Name}] = &disk{zone: d.Zone, kind: d.DiskType, sizeGB: d.SizeGB, users: map[string]string{}}
	}
	fmt.Fprintln(w.out, "Apply complete!")
	return nil
}

func (w *workspace) Destroy(ctx context.Context) error {
	vm, d, err := w.load()
	if err != nil {
		return err
	}
	fmt.Fprintln(w.out, "Destroying...")
	if err := w.cloud.wait(ctx, 2); err != nil {
		return err
	}
	w.cloud.mu.Lock()
	defer w.cloud.mu.Unlock()
	if vm != nil {
		delete(w.cloud.vms, key{vm.ProjectID, vm.VMName})
		for k, attached := range w.cloud.disks {
			if k.project == vm.ProjectID {
				delete(attached.users, vm.VMName)
			}
		}
	} else {
		delete(w.cloud.disks, key{d.ProjectID, d.Name})
	}
	fmt.Fprintln(w.out, "Destroy complete!")
	return nil
}

func (w *workspace) Import(ctx context.Context, _, id string) error {
	fmt.Fprintln(w.out, "Importing "+id)
	return w.cloud.wait(ctx, 1)
}

// tunnels implements core.TunnelManager without opening any port.
type tunnels struct {
	mu      sync.Mutex
	up      map[string]map[string]int // the PID by VM and "local:remote"
	nextPID int
}

const sshPort = "22"

func (t *tunnels) Refresh() {}

func (t *tunnels) StartTunnel(cfg config.Config, pp config.PortPair) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if vm := t.owner(pp.Local); vm != "" {
		return fmt.Errorf("port %s already in use by tunnel for %s", pp.Local, vm)
	}
	if t.up[cfg.VMName] == nil {
		t.up[cfg.VMName] = map[string]int{}
	}
	t.nextPID++
	t.up[cfg.VMName][pp.Local+":"+pp.Remote] = t.nextPID
	return nil
}

// owner returns the VM with a tunnel from the local port. The caller holds t.mu.
func (t *tunnels) owner(local string) string {
	for vm, tunnels := range t.up {
		for key := range tunnels {
			if strings.HasPrefix(key, local+":") {
				return vm
			}
		}
	}
	return ""
}

func (t *tunnels) StopTunnel(vm string, pp config.PortPair) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.up[vm], pp.Local+":"+pp.Remote)
}

func (t *tunnels) StopAll(vm string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.up, vm)
}

func (t *tunnels) ActivePIDsForVM(vm string) map[string]int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return maps.Clone(t.up[vm])
}

func (t *tunnels) StartTransferTunnel(cfg config.Config, local string) error {
	return t.StartTunnel(cfg, config.PortPair{Local: local, Remote: sshPort})
}

func (t *tunnels) StopTransferTunnels() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for vm := range t.up {
		t.stopTransfer(vm)
	}
}

func (t *tunnels) StopTransferTunnel(vm string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.stopTransfer(vm)
}

func (t *tunnels) stopTransfer(vm string) {
	maps.DeleteFunc(t.up[vm], func(key string, _ int) bool { return strings.HasSuffix(key, ":"+sshPort) })
}

func (t *tunnels) FreeTransferPort(start int) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	for t.owner(strconv.Itoa(start)) != "" {
		start++
	}
	return strconv.Itoa(start)
}

func (t *tunnels) ReuseTransferTunnel(vm string) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	for key := range t.up[vm] {
		if local, ok := strings.CutSuffix(key, ":"+sshPort); ok {
			return local
		}
	}
	return ""
}
