package core

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/vindhyadatascience/vmup/assets"
	"github.com/vindhyadatascience/vmup/internal/config"
	"github.com/vindhyadatascience/vmup/internal/gcloud"
)

const minDiskGB = 10

// Disk is a data disk vmup manages.
type Disk struct {
	Config    config.DiskConfig
	Status    string   // the Compute Engine status, or "UNKNOWN"
	StatusErr error    // why the status could not be read, or nil
	Users     []string // the VMs it is attached to, whether or not vmup manages them
	Mode      string   // "rw" or "ro"; empty if not attached or not known
	SizeGB    string   // the actual size and type; empty if not known
	DiskType  string
}

// LoadDisk reads the saved configuration of a disk, or returns *NotFoundError.
func LoadDisk(name string) (config.DiskConfig, error) {
	if !safeName(name) {
		return config.DiskConfig{}, &NotFoundError{Disk: name}
	}
	cfg, err := config.LoadDiskTFVars(diskTFVarsPath(name))
	if errors.Is(err, fs.ErrNotExist) {
		return config.DiskConfig{}, &NotFoundError{Disk: name}
	}
	if err != nil {
		return config.DiskConfig{}, fmt.Errorf("read configuration of disk %s: %w", name, err)
	}
	cfg.Name = name
	return cfg, nil
}

func diskTFVarsPath(name string) string {
	return filepath.Join(config.DiskDir(name), "terraform.tfvars")
}

// loadDisks reads the configurations of all disks, skipping unreadable ones.
func loadDisks() []config.DiskConfig {
	var cfgs []config.DiskConfig
	for _, name := range config.ListDisks() {
		if cfg, err := LoadDisk(name); err == nil {
			cfgs = append(cfgs, cfg)
		}
	}
	return cfgs
}

func diskWhere(cfg config.DiskConfig) string {
	return fmt.Sprintf("project '%s' zone '%s'", cfg.ProjectID, cfg.Zone)
}

// ListDisks returns every managed disk with its state. A project that cannot be
// queried does not fail the call: its disks come back with status "UNKNOWN" and
// StatusErr set.
func (c *Core) ListDisks(ctx context.Context) ([]Disk, error) {
	return c.describeDisks(ctx, loadDisks())
}

// DiskStatus returns one disk as ListDisks does.
func (c *Core) DiskStatus(ctx context.Context, name string) (Disk, error) {
	cfg, err := LoadDisk(name)
	if err != nil {
		return Disk{}, err
	}
	disks, err := c.describeDisks(ctx, []config.DiskConfig{cfg})
	if err != nil {
		return Disk{}, err
	}
	return disks[0], nil
}

func (c *Core) describeDisks(ctx context.Context, cfgs []config.DiskConfig) ([]Disk, error) {
	ids := make([]string, len(cfgs))
	for i, cfg := range cfgs {
		ids[i] = cfg.ProjectID
	}
	projects, err := c.readProjects(ctx, ids)
	if err != nil {
		return nil, err
	}
	disks := make([]Disk, len(cfgs))
	for i, cfg := range cfgs {
		p := projects[cfg.ProjectID]
		d := Disk{Config: cfg, Status: statusUnknown, StatusErr: p.disksErr}
		if info, ok := p.disks[cfg.Name]; ok {
			d.Status, d.Users, d.SizeGB, d.DiskType = info.Status, info.Users, info.SizeGB, info.DiskType
		}
		if len(d.Users) > 0 {
			for _, a := range p.instances[d.Users[0]].Disks {
				if a.DiskName != cfg.Name {
					continue
				}
				switch a.Mode {
				case "READ_WRITE":
					d.Mode = "rw"
				case "READ_ONLY":
					d.Mode = "ro"
				}
			}
		}
		disks[i] = d
	}
	return disks, nil
}

// DisksForVM returns the managed disks in the VM's project and zone, which are
// the ones it could attach. It does not check whether they are in use.
func DisksForVM(vm string) ([]config.DiskConfig, error) {
	cfg, err := LoadVM(vm)
	if err != nil {
		return nil, err
	}
	var out []config.DiskConfig
	for _, d := range loadDisks() {
		if d.ProjectID == cfg.ProjectID && d.Zone == cfg.Zone {
			out = append(out, d)
		}
	}
	return out, nil
}

// VMsForDisk returns the running managed VMs in the disk's project and zone,
// which are the ones it could be attached to and mounted on.
func (c *Core) VMsForDisk(ctx context.Context, disk string) ([]VM, error) {
	d, err := LoadDisk(disk)
	if err != nil {
		return nil, err
	}
	var cfgs []config.Config
	for _, cfg := range loadVMs() {
		if cfg.ProjectID == d.ProjectID && cfg.Zone == d.Zone {
			cfgs = append(cfgs, cfg)
		}
	}
	vms, err := c.describe(ctx, cfgs)
	if err != nil {
		return nil, err
	}
	var running []VM
	for _, vm := range vms {
		if vm.Status == statusRunning {
			running = append(running, vm)
		}
	}
	return running, nil
}

// DiskPlan says what CreateDisk or ResizeDisk would do.
type DiskPlan struct {
	Config config.DiskConfig // the configuration that would be applied
	Create bool
	FromGB int // the current size; 0 when creating
	ToGB   int
	// MonthlyUSD roughly estimates what the disk will cost per month, attached
	// or not, at us-central1 list prices. 0 means unknown.
	MonthlyUSD float64
}

// diskUSDPerGB is the monthly list price in us-central1.
var diskUSDPerGB = map[string]float64{"pd-standard": 0.04, "pd-balanced": 0.10, "pd-ssd": 0.17}

// PlanCreateDisk reports what CreateDisk would do with cfg, or why it would
// refuse.
func (c *Core) PlanCreateDisk(ctx context.Context, cfg config.DiskConfig) (DiskPlan, error) {
	size, err := checkNewDisk(cfg)
	if err != nil {
		return DiskPlan{}, err
	}
	if saved, err := LoadDisk(cfg.Name); err == nil {
		// Creating it may have failed earlier, and can then be tried again.
		if err := c.checkGone(ctx, saved); err != nil {
			return DiskPlan{}, err
		}
	}
	return DiskPlan{Config: cfg, Create: true, ToGB: size, MonthlyUSD: float64(size) * diskUSDPerGB[cfg.DiskType]}, nil
}

// checkGone returns *DiskExistsError unless Google Cloud no longer has, or
// never had, the disk saved describes.
func (c *Core) checkGone(ctx context.Context, saved config.DiskConfig) error {
	if err := c.checkLogin(ctx); err != nil {
		return err
	}
	_, err := c.GCloud.Disk(ctx, saved)
	if errors.Is(err, gcloud.ErrDiskNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("look up disk '%s': %w", saved.Name, err)
	}
	return &DiskExistsError{Config: saved}
}

func checkNewDisk(cfg config.DiskConfig) (sizeGB int, err error) {
	if err := CheckDiskPlace(cfg); err != nil {
		return 0, err
	}
	if cfg.DiskType == "" || strings.ContainsAny(cfg.DiskType, "\"\r\n") {
		return 0, &InvalidConfigError{Field: "disk type", Reason: "use pd-standard, pd-balanced or pd-ssd"}
	}
	sizeGB, err = strconv.Atoi(cfg.SizeGB)
	if err != nil || sizeGB < minDiskGB {
		return 0, &InvalidConfigError{Field: "disk size", Reason: fmt.Sprintf("use a whole number of GB, at least %d", minDiskGB)}
	}
	return sizeGB, nil
}

// CheckDiskPlace returns *InvalidConfigError unless cfg has what identifies a
// disk: a name, a project and a zone.
func CheckDiskPlace(cfg config.DiskConfig) error {
	if !instanceName.MatchString(cfg.Name) {
		return &InvalidConfigError{Field: "disk name",
			Reason: "use at most 63 lowercase letters, digits and hyphens, starting with a letter and not ending with a hyphen"}
	}
	for _, f := range []struct{ name, value string }{{"project ID", cfg.ProjectID}, {"zone", cfg.Zone}} {
		if strings.TrimSpace(f.value) == "" {
			return &InvalidConfigError{Field: f.name, Reason: "it is empty"}
		}
		if strings.ContainsAny(f.value, "\"\r\n") {
			return &InvalidConfigError{Field: f.name, Reason: "it contains a quote or a line break"}
		}
	}
	return nil
}

// CreateDisk creates a data disk. It asks Confirm first.
func (c *Core) CreateDisk(ctx context.Context, cfg config.DiskConfig) error {
	name := cfg.Name
	if _, err := checkNewDisk(cfg); err != nil {
		return err
	}
	if err := c.checkAuth(ctx, c.diskSay(name)); err != nil {
		return err
	}
	unlock, err := c.confirmDiskPlan(
		func() (DiskPlan, error) { return c.PlanCreateDisk(ctx, cfg) },
		Question{Action: ActionCreateDisk, Disk: name,
			Text: fmt.Sprintf("Create a %s GB %s disk '%s'?", cfg.SizeGB, cfg.DiskType, name)})
	if err != nil {
		return err
	}
	defer unlock()

	err = c.diskTerraform(ctx, cfg, assets.DiskTF, func(ws Workspace) error {
		c.diskStep(name, "Running terraform apply...")
		return tfError("apply", ws.Apply(ctx))
	})
	if err != nil {
		return err
	}
	c.diskStep(name, fmt.Sprintf("Data disk '%s' created successfully.", name))
	return nil
}

// ImportDisk puts an existing disk under vmup's management without changing it.
// Only cfg's Name, ProjectID and Zone matter; the rest is read from Google
// Cloud. It returns the resulting configuration.
func (c *Core) ImportDisk(ctx context.Context, cfg config.DiskConfig) (config.DiskConfig, error) {
	name := cfg.Name
	if err := CheckDiskPlace(cfg); err != nil {
		return cfg, err
	}
	unlock, err := c.lockDisk(name, "import disk")
	if err != nil {
		return cfg, err
	}
	defer unlock()
	if err := c.checkAuth(ctx, c.diskSay(name)); err != nil {
		return cfg, err
	}

	if saved, err := LoadDisk(name); err == nil {
		if saved.ProjectID == cfg.ProjectID && saved.Zone == cfg.Zone {
			// Left by an earlier attempt, or terraform will say it has it.
			cfg.Formatted = saved.Formatted
		} else if err := c.checkGone(ctx, saved); err != nil {
			return cfg, err
		}
	}

	c.diskStep(name, fmt.Sprintf("Verifying disk '%s' exists in %s/%s...", name, cfg.ProjectID, cfg.Zone))
	info, err := c.GCloud.Disk(ctx, cfg)
	if errors.Is(err, gcloud.ErrDiskNotFound) {
		return cfg, &NotFoundError{Disk: name, Where: diskWhere(cfg)}
	}
	if err != nil {
		return cfg, fmt.Errorf("look up disk '%s': %w", name, err)
	}
	cfg.SizeGB, cfg.DiskType = info.SizeGB, info.DiskType

	err = c.diskTerraform(ctx, cfg, assets.DiskTF, func(ws Workspace) error {
		id := fmt.Sprintf("projects/%s/zones/%s/disks/%s", cfg.ProjectID, cfg.Zone, name)
		c.diskStep(name, fmt.Sprintf("Running terraform import for %s...", id))
		return tfError("import", ws.Import(ctx, "google_compute_disk.data", id))
	})
	if err != nil {
		return cfg, err
	}
	c.diskStep(name, fmt.Sprintf("Disk '%s' imported and now managed by vmup.", name))
	return cfg, nil
}

// PlanResizeDisk reports what ResizeDisk would do, or why it would refuse.
func (c *Core) PlanResizeDisk(ctx context.Context, name string, sizeGB int) (DiskPlan, error) {
	if _, err := LoadDisk(name); err != nil {
		return DiskPlan{}, err
	}
	if err := c.checkLogin(ctx); err != nil {
		return DiskPlan{}, err
	}
	return c.planResize(ctx, name, sizeGB)
}

func (c *Core) planResize(ctx context.Context, name string, sizeGB int) (DiskPlan, error) {
	cfg, err := LoadDisk(name)
	if err != nil {
		return DiskPlan{}, err
	}
	info, err := c.GCloud.Disk(ctx, cfg)
	if errors.Is(err, gcloud.ErrDiskNotFound) {
		return DiskPlan{}, &NotFoundError{Disk: name, Where: diskWhere(cfg)}
	}
	if err != nil {
		return DiskPlan{}, fmt.Errorf("look up disk '%s': %w", name, err)
	}
	current, err := strconv.Atoi(info.SizeGB)
	if err != nil {
		return DiskPlan{}, fmt.Errorf("read size of disk '%s': %w", name, err)
	}
	if sizeGB <= current {
		return DiskPlan{}, &InvalidConfigError{Field: "disk size",
			Reason: fmt.Sprintf("disks can only grow, and '%s' already has %d GB", name, current)}
	}
	cfg.SizeGB = strconv.Itoa(sizeGB)
	return DiskPlan{Config: cfg, FromGB: current, ToGB: sizeGB, MonthlyUSD: float64(sizeGB) * diskUSDPerGB[cfg.DiskType]}, nil
}

// ResizeDisk grows a disk; disks cannot shrink. The filesystem on it is not
// grown. It asks Confirm first.
func (c *Core) ResizeDisk(ctx context.Context, name string, sizeGB int) error {
	if _, err := LoadDisk(name); err != nil {
		return err
	}
	if err := c.checkAuth(ctx, c.diskSay(name)); err != nil {
		return err
	}
	var cfg config.DiskConfig
	unlock, err := c.confirmDiskPlan(
		func() (DiskPlan, error) {
			plan, err := c.planResize(ctx, name, sizeGB)
			cfg = plan.Config
			return plan, err
		},
		Question{Action: ActionResizeDisk, Disk: name,
			Text: fmt.Sprintf("Grow disk '%s' to %d GB? It cannot be shrunk again.", name, sizeGB)})
	if err != nil {
		return err
	}
	defer unlock()

	// This also restores the protection an unfinished DeleteDisk took away.
	err = c.diskTerraform(ctx, cfg, assets.DiskTF, func(ws Workspace) error {
		c.diskStep(name, "Running terraform apply to resize disk...")
		return tfError("apply", ws.Apply(ctx))
	})
	if err != nil {
		return err
	}
	c.diskStep(name, fmt.Sprintf("Disk '%s' resized to %d GB.", name, sizeGB))
	return nil
}

// confirmDiskPlan asks q about a plan and takes the disk's lock. The plan is
// made again under the lock, as another process may have got in between.
func (c *Core) confirmDiskPlan(makePlan func() (DiskPlan, error), q Question) (unlock func(), err error) {
	plan, err := makePlan()
	if err != nil {
		return nil, err
	}
	q.DiskPlan = &plan
	if err := c.confirm(q); err != nil {
		return nil, err
	}
	unlock, err = c.lockDisk(q.Disk, string(q.Action))
	if err != nil {
		return nil, err
	}
	now, err := makePlan()
	if err == nil && now != plan {
		err = fmt.Errorf("disk '%s' was changed by another vmup in the meantime; try again", q.Disk)
	}
	if err != nil {
		unlock()
		return nil, err
	}
	return unlock, nil
}

// DeleteDisk destroys a disk with its data, and forgets it. It refuses with
// *DiskAttachedError while the disk is attached to a VM. It asks Confirm first.
func (c *Core) DeleteDisk(ctx context.Context, name string) error {
	if _, err := LoadDisk(name); err != nil {
		return err
	}
	if err := c.confirm(Question{Action: ActionDeleteDisk, Disk: name,
		Text: fmt.Sprintf("Delete disk '%s'? This permanently destroys the data and cannot be undone.", name)}); err != nil {
		return err
	}
	unlock, err := c.lockDisk(name, string(ActionDeleteDisk))
	if err != nil {
		return err
	}
	defer unlock()
	cfg, err := LoadDisk(name)
	if err != nil {
		return err // another process deleted it before we got the lock
	}
	if err := c.checkAuth(ctx, c.diskSay(name)); err != nil {
		return err
	}

	// Terraform would detach the disk from a VM using it.
	info, err := c.GCloud.Disk(ctx, cfg)
	if err != nil && !errors.Is(err, gcloud.ErrDiskNotFound) {
		return fmt.Errorf("check whether disk '%s' is attached: %w", name, err)
	}
	if len(info.Users) > 0 {
		return &DiskAttachedError{Disk: name, VMs: info.Users}
	}

	c.diskStep(name, "Removing prevent_destroy lifecycle rule...")
	err = c.diskTerraform(ctx, cfg, assets.DiskDeletableTF, func(ws Workspace) error {
		c.diskStep(name, "Running terraform apply to update lifecycle...")
		if err := ws.Apply(ctx); err != nil {
			return tfError("apply", err)
		}
		c.diskStep(name, "Running terraform destroy...")
		return tfError("destroy", ws.Destroy(ctx))
	})
	if err != nil {
		return err
	}

	c.diskStep(name, "Cleaning up disk directory...")
	if err := os.RemoveAll(config.DiskDir(name)); err != nil {
		c.emit(Warning{Disk: name, Text: fmt.Sprintf("could not remove %s: %v", config.DiskDir(name), err)})
	}
	c.diskStep(name, fmt.Sprintf("Data disk '%s' deleted.", name))
	return nil
}

// diskTerraform saves cfg and the template, and runs fn in the disk's
// initialised terraform directory.
func (c *Core) diskTerraform(ctx context.Context, cfg config.DiskConfig, template string, fn func(Workspace) error) error {
	dir := config.DiskDir(cfg.Name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create disk dir: %w", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(template), 0o644); err != nil {
		return fmt.Errorf("write disk main.tf: %w", err)
	}
	if err := config.WriteDiskTFVars(diskTFVarsPath(cfg.Name), cfg); err != nil {
		return fmt.Errorf("write disk tfvars: %w", err)
	}
	c.diskStep(cfg.Name, "Checking Terraform installation...")
	execPath, err := c.InstallTerraform(ctx)
	if err != nil {
		return err
	}
	return c.withTerraform(Output{Disk: cfg.Name}, dir, execPath, func(ws Workspace) error {
		c.diskStep(cfg.Name, "Running terraform init...")
		if err := ws.Init(ctx); err != nil {
			return tfError("init", err)
		}
		return fn(ws)
	})
}

func tfError(step string, err error) error {
	if err == nil {
		return nil
	}
	return &TerraformError{Step: step, Err: err}
}

func (c *Core) diskStep(disk, text string) { c.emit(Step{Disk: disk, Text: text}) }

func (c *Core) diskSay(disk string) func(string) {
	return func(text string) { c.diskStep(disk, text) }
}

// AttachOptions says how AttachDisk is to attach a disk.
type AttachOptions struct {
	Disk string
	VM   string
	Mode string // "rw" (the default), for one VM only, or "ro", for any number

	// Mount also mounts the disk on the VM, now and at every boot. The rest
	// applies only then. A blank disk is formatted, which needs mode "rw".
	Mount      bool
	MountPoint string // default /mnt/disks/<disk>
	Format     bool   // format it even if it has a filesystem, erasing its data
	FSType     string // for formatting: "ext4" (the default) or "xfs"
	Owner      string // the user to own the mount point; empty leaves it as it is
}

// AttachResult says how far AttachDisk got; it is valid with an error too.
type AttachResult struct {
	Attached  bool
	Formatted bool
	Mounted   bool
	Device    string // the disk's device on the VM, if Mount was asked for
}

// These go into commands that run as root on the VM.
var (
	mountPointPattern = regexp.MustCompile(`^/[A-Za-z0-9._/-]+$`)
	ownerPattern      = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]*$`)
)

// Normalize fills in the defaults, or returns *InvalidConfigError if the options
// cannot be used. AttachDisk calls it itself.
func (o *AttachOptions) Normalize() error {
	if o.Mode == "" {
		o.Mode = "rw"
	}
	if o.Mode != "rw" && o.Mode != "ro" {
		return &InvalidConfigError{Field: "mode", Reason: "use rw or ro"}
	}
	if !o.Mount {
		if o.Format {
			return &InvalidConfigError{Field: "format", Reason: "a disk is only formatted when it is mounted"}
		}
		return nil
	}
	if o.Format && o.Mode == "ro" {
		return &InvalidConfigError{Field: "format", Reason: "it requires read/write mode"}
	}
	if o.MountPoint == "" {
		o.MountPoint = "/mnt/disks/" + o.Disk
	}
	o.MountPoint = strings.TrimSpace(o.MountPoint)
	if !mountPointPattern.MatchString(o.MountPoint) || strings.Contains(o.MountPoint, "..") || path.Clean(o.MountPoint) == "/" {
		return &InvalidConfigError{Field: "mount point",
			Reason: "use an absolute path of letters, digits, dots, hyphens and underscores"}
	}
	if o.FSType == "" {
		o.FSType = "ext4"
	}
	if o.FSType != "ext4" && o.FSType != "xfs" {
		return &InvalidConfigError{Field: "filesystem", Reason: "use ext4 or xfs"}
	}
	if o.Owner = strings.TrimSpace(o.Owner); o.Owner != "" && !ownerPattern.MatchString(o.Owner) {
		return &InvalidConfigError{Field: "owner", Reason: fmt.Sprintf("%q is not a user name", o.Owner)}
	}
	return nil
}

// AttachDisk attaches a disk to a managed VM in the same project and zone and,
// if asked, mounts it; for that the VM has to be running. It asks Confirm only
// if opts.Format is set. If attaching works and mounting does not, the disk
// stays attached: see AttachResult.
func (c *Core) AttachDisk(ctx context.Context, opts AttachOptions) (AttachResult, error) {
	var res AttachResult
	disk, err := LoadDisk(opts.Disk)
	if err != nil {
		return res, err
	}
	vm, err := LoadVM(opts.VM)
	if err != nil {
		return res, err
	}
	if err := opts.Normalize(); err != nil {
		return res, err
	}
	if disk.ProjectID != vm.ProjectID || disk.Zone != vm.Zone {
		return res, &InvalidConfigError{Field: "VM", Reason: fmt.Sprintf(
			"the disk is in %s, but '%s' is in project '%s' zone '%s'", diskWhere(disk), vm.VMName, vm.ProjectID, vm.Zone)}
	}
	if opts.Format {
		if err := c.confirm(Question{Action: ActionFormatDisk, Disk: disk.Name, VM: vm.VMName,
			Text: fmt.Sprintf("Format disk '%s'? This erases all data on it.", disk.Name)}); err != nil {
			return res, err
		}
	}
	unlock, err := c.lockDisk(disk.Name, "attach disk")
	if err != nil {
		return res, err
	}
	defer unlock()

	say := func(format string, args ...any) {
		c.emit(Step{VM: vm.VMName, Disk: disk.Name, Text: fmt.Sprintf(format, args...)})
	}
	say("Checking GCP authentication...")
	if err := c.checkLogin(ctx); err != nil {
		return res, err
	}
	if opts.Mount {
		status := c.GCloud.InstanceStatus(ctx, vm)
		if err := ctx.Err(); err != nil {
			return res, err
		}
		if status != statusRunning {
			return res, &NotRunningError{VM: vm.VMName, Status: status}
		}
	}
	say("Attaching disk '%s' to instance '%s' (mode: %s)...", disk.Name, vm.VMName, opts.Mode)
	if err := c.GCloud.AttachDisk(ctx, vm, disk.Name, opts.Mode); err != nil {
		return res, err
	}
	res.Attached = true
	say("Disk '%s' attached to '%s'.", disk.Name, vm.VMName)
	if !opts.Mount {
		return res, nil
	}
	if err := c.mount(ctx, vm, opts, &res, say); err != nil {
		return res, fmt.Errorf("disk attached but not mounted: %w", err)
	}
	say("Disk '%s' attached and mounted at %s on '%s'.", disk.Name, opts.MountPoint, vm.VMName)
	return res, nil
}

func (c *Core) mount(ctx context.Context, vm config.Config, opts AttachOptions, res *AttachResult, say func(string, ...any)) error {
	if err := c.waitForSSH(ctx, vm); err != nil {
		return err
	}
	say("Finding disk device...")
	device, err := c.GCloud.FindDiskDevice(ctx, vm, opts.Disk, func(attempt int) {
		say("  Device not ready yet (attempt %d), retrying...", attempt)
	})
	if err != nil {
		return err
	}
	res.Device = device
	say("Disk device: %s", device)

	say("Checking filesystem on %s...", device)
	fsType, err := c.GCloud.FilesystemType(ctx, vm, device)
	if err != nil {
		return err // guessing that there is none would erase the disk
	}
	hasFS := fsType != ""
	switch {
	case opts.Mode == "ro" && !hasFS:
		return errors.New("it has no filesystem, and formatting it requires read/write mode")
	case opts.Mode == "ro":
		say("Read-only mode — skipping format.")
	case hasFS && !opts.Format:
		say("Filesystem detected — skipping format.")
	default:
		if hasFS {
			c.emit(Warning{VM: vm.VMName, Disk: opts.Disk, Text: "disk already has a filesystem — formatting as requested."})
		} else {
			say("Disk has no filesystem — formatting is required.")
		}
		say("Formatting %s as %s...", device, opts.FSType)
		if err := c.GCloud.FormatDisk(ctx, vm, device, opts.FSType); err != nil {
			return err
		}
		res.Formatted = true
		fsType = opts.FSType
		say("Format complete.")
		if err := markFormatted(opts.Disk); err != nil {
			c.emit(Warning{Disk: opts.Disk, Text: fmt.Sprintf("could not save that the disk is formatted: %v", err)})
		}
	}

	say("Cleaning up any stale mount...")
	_ = c.GCloud.UnmountDisk(ctx, vm, device)
	say("Mounting %s at %s (mode: %s)...", device, opts.MountPoint, opts.Mode)
	if err := c.GCloud.MountDisk(ctx, vm, device, opts.MountPoint, opts.Mode); err != nil {
		return err
	}
	res.Mounted = true
	say("Disk mounted.")

	// It is mounted for this session even if the rest fails.
	say("Configuring /etc/fstab for persistent mount...")
	if err := c.GCloud.ConfigureFstab(ctx, vm, device, opts.MountPoint, fsType, opts.Mode); err != nil {
		c.emit(Warning{VM: vm.VMName, Disk: opts.Disk, Text: fmt.Sprintf("fstab configuration failed: %v", err)})
	} else {
		say("Fstab configured (with nofail).")
	}
	if opts.Owner != "" && opts.Mode != "ro" {
		say("Setting ownership to %s...", opts.Owner)
		if err := c.GCloud.SetMountOwnership(ctx, vm, opts.MountPoint, opts.Owner); err != nil {
			c.emit(Warning{VM: vm.VMName, Disk: opts.Disk, Text: fmt.Sprintf("ownership change failed: %v", err)})
		} else {
			say("Ownership set.")
		}
	}
	return nil
}

func markFormatted(disk string) error {
	cfg, err := LoadDisk(disk)
	if err != nil {
		return err
	}
	cfg.Formatted = "true"
	return config.WriteDiskTFVars(diskTFVarsPath(disk), cfg)
}

// DetachResult is what detaching did for one disk and VM.
type DetachResult struct {
	Disk string
	VM   string
	Err  error // why it could not be detached, or nil
}

// DetachDisk detaches a disk from a VM, unmounting it first if the VM is
// running. vmup need not manage the VM.
func (c *Core) DetachDisk(ctx context.Context, disk, vm string) error {
	res, err := c.detach(ctx, []string{disk}, func(config.DiskConfig) ([]string, error) { return []string{vm}, nil })
	if err != nil {
		return err
	}
	return res[0].Err
}

// DetachDiskFromAll detaches a disk from every VM it is attached to. One VM
// failing does not stop the rest or fail the operation: check each
// DetachResult.
func (c *Core) DetachDiskFromAll(ctx context.Context, disk string) ([]DetachResult, error) {
	return c.detach(ctx, []string{disk}, func(cfg config.DiskConfig) ([]string, error) {
		info, err := c.GCloud.Disk(ctx, cfg)
		if err != nil {
			return nil, fmt.Errorf("look up disk '%s': %w", disk, err)
		}
		return info.Users, nil
	})
}

// DetachDisksFromVM detaches several disks from one VM. One disk failing does
// not stop the rest or fail the operation: check each DetachResult.
func (c *Core) DetachDisksFromVM(ctx context.Context, vm string, disks []string) ([]DetachResult, error) {
	return c.detach(ctx, disks, func(config.DiskConfig) ([]string, error) { return []string{vm}, nil })
}

// detach detaches each disk from the VMs that users returns for it.
func (c *Core) detach(ctx context.Context, disks []string, users func(config.DiskConfig) ([]string, error)) ([]DetachResult, error) {
	cfgs := make([]config.DiskConfig, len(disks))
	for i, name := range disks {
		cfg, err := LoadDisk(name)
		if err != nil {
			return nil, err
		}
		cfgs[i] = cfg
	}
	c.step("", "Checking GCP authentication...")
	if err := c.checkLogin(ctx); err != nil {
		return nil, err
	}
	var results []DetachResult
	for _, cfg := range cfgs {
		vms, err := users(cfg)
		if err != nil {
			return results, err
		}
		for _, vm := range vms {
			err := c.detachOne(ctx, cfg, vm)
			if ctx.Err() != nil {
				return results, ctx.Err()
			}
			if err != nil && len(cfgs)*len(vms) > 1 {
				c.emit(Warning{VM: vm, Disk: cfg.Name, Text: fmt.Sprintf("failed to detach '%s' from '%s': %v", cfg.Name, vm, err)})
			}
			results = append(results, DetachResult{Disk: cfg.Name, VM: vm, Err: err})
		}
	}
	return results, nil
}

func (c *Core) detachOne(ctx context.Context, disk config.DiskConfig, name string) error {
	if !instanceName.MatchString(name) {
		return &NotFoundError{VM: name}
	}
	unlock, err := c.lockDisk(disk.Name, "detach disk")
	if err != nil {
		return err
	}
	defer unlock()
	say := func(format string, args ...any) {
		c.emit(Step{VM: name, Disk: disk.Name, Text: fmt.Sprintf(format, args...)})
	}

	// A VM can only use disks of its own project and zone.
	vm := config.Config{VMName: name, ProjectID: disk.ProjectID, Zone: disk.Zone}
	if c.GCloud.InstanceStatus(ctx, vm) == statusRunning {
		say("Unmounting '%s' on '%s' and cleaning up fstab...", disk.Name, name)
		device, err := c.GCloud.FindDiskDevice(ctx, vm, disk.Name, nil)
		if err == nil {
			err = c.GCloud.UnmountDisk(ctx, vm, device)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			c.emit(Warning{VM: name, Disk: disk.Name, Text: fmt.Sprintf("could not unmount '%s', detaching anyway: %v", disk.Name, err)})
		} else {
			say("Disk unmounted.")
		}
	}
	say("Detaching disk '%s' from instance '%s'...", disk.Name, name)
	if err := c.GCloud.DetachDisk(ctx, vm, disk.Name); err != nil {
		return err
	}
	say("Disk '%s' detached from '%s'.", disk.Name, name)
	return nil
}
