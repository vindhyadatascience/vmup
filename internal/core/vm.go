package core

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/vindhyadatascience/vmup/assets"
	"github.com/vindhyadatascience/vmup/internal/config"
	"github.com/vindhyadatascience/vmup/internal/gcloud"
	"github.com/vindhyadatascience/vmup/internal/platform"
)

const (
	statusRunning = "RUNNING"
	statusUnknown = "UNKNOWN"
)

// VM is a VM vmup manages.
type VM struct {
	Config    config.Config
	Status    string // the Compute Engine status, or "UNKNOWN"
	StatusErr error  // why the status could not be read, or nil
	Disks     []AttachedDisk
	Tunnels   []Tunnel
}

// AttachedDisk is a data disk vmup manages that is attached to a VM.
type AttachedDisk struct {
	Config config.DiskConfig
	SizeGB string // the actual size, which may differ from the configured one
	Mode   string // "rw" or "ro"
}

// LoadVM reads the saved configuration of a VM, or returns *NotFoundError.
func LoadVM(name string) (config.Config, error) {
	if !safeName(name) {
		return config.Config{}, &NotFoundError{VM: name}
	}
	cfg, err := config.LoadTFVars(tfvarsPath(name))
	if errors.Is(err, fs.ErrNotExist) {
		return config.Config{}, &NotFoundError{VM: name}
	}
	if err != nil {
		return config.Config{}, fmt.Errorf("read configuration of %s: %w", name, err)
	}
	cfg.VMName = name
	return cfg, nil
}

func tfvarsPath(name string) string {
	return filepath.Join(config.ProjectDir(name), "terraform.tfvars")
}

// safeName reports whether name is a single path element, so that it cannot
// lead outside the projects directory.
func safeName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, `/\:`)
}

// ListVMs returns every managed VM with its status, data disks and tunnels. A
// project that cannot be queried does not fail the call: its VMs come back with
// status "UNKNOWN" and StatusErr set.
func (c *Core) ListVMs(ctx context.Context) ([]VM, error) {
	c.Tunnels.Refresh()
	return c.describe(ctx, loadVMs())
}

// VMStatus returns one VM as ListVMs does.
func (c *Core) VMStatus(ctx context.Context, name string) (VM, error) {
	cfg, err := LoadVM(name)
	if err != nil {
		return VM{}, err
	}
	c.Tunnels.Refresh()
	vms, err := c.describe(ctx, []config.Config{cfg})
	if err != nil {
		return VM{}, err
	}
	return vms[0], nil
}

// loadVMs reads the configurations of all VMs, skipping unreadable ones.
func loadVMs() []config.Config {
	var cfgs []config.Config
	for _, name := range config.ListProjects() {
		if cfg, err := LoadVM(name); err == nil {
			cfgs = append(cfgs, cfg)
		}
	}
	return cfgs
}

// project is what a Google Cloud project holds, by name.
type project struct {
	instances    map[string]gcloud.InstanceInfo
	instancesErr error
	disks        map[string]gcloud.DiskInfo
	disksErr     error
}

// readProjects reads each project in ids, which may repeat, once.
func (c *Core) readProjects(ctx context.Context, ids []string) (map[string]*project, error) {
	projects := make(map[string]*project)
	var wg sync.WaitGroup
	for _, id := range ids {
		if projects[id] != nil {
			continue
		}
		p := &project{}
		projects[id] = p
		wg.Add(2)
		go func() {
			defer wg.Done()
			p.instances, p.instancesErr = c.GCloud.Instances(ctx, id)
		}()
		go func() {
			defer wg.Done()
			p.disks, p.disksErr = c.GCloud.Disks(ctx, id)
		}()
	}
	wg.Wait()
	return projects, ctx.Err()
}

// describe looks up the VMs' state with two requests per project, however many
// VMs it has.
func (c *Core) describe(ctx context.Context, cfgs []config.Config) ([]VM, error) {
	ids := make([]string, len(cfgs))
	for i, cfg := range cfgs {
		ids[i] = cfg.ProjectID
	}
	projects, err := c.readProjects(ctx, ids)
	if err != nil {
		return nil, err
	}
	diskCfgs := loadDisks()

	vms := make([]VM, len(cfgs))
	for i, cfg := range cfgs {
		p := projects[cfg.ProjectID]
		vm := VM{Config: cfg, Status: statusUnknown, StatusErr: p.instancesErr, Tunnels: c.VMTunnels(cfg.VMName)}
		inst, found := p.instances[cfg.VMName]
		if found {
			vm.Status = inst.Status
		}
		for _, d := range diskCfgs {
			if d.ProjectID != cfg.ProjectID {
				continue
			}
			info := p.disks[d.Name]
			for _, user := range info.Users {
				if user != cfg.VMName {
					continue
				}
				ad := AttachedDisk{Config: d, SizeGB: d.SizeGB, Mode: "rw"}
				if info.SizeGB != "" {
					ad.SizeGB = info.SizeGB
				}
				for _, a := range inst.Disks {
					if a.DiskName == d.Name && a.Mode == "READ_ONLY" {
						ad.Mode = "ro"
					}
				}
				vm.Disks = append(vm.Disks, ad)
			}
		}
		vms[i] = vm
	}
	return vms, nil
}

// Change is one setting ApplyVM would change.
type Change struct {
	Field    string
	From, To string
	// Replaces means terraform may be unable to change it in place, and would
	// then destroy the VM, boot disk included, and create it anew.
	Replaces bool
}

// VMPlan says what ApplyVM would do.
type VMPlan struct {
	Config  config.Config // the configuration that would be applied
	Create  bool          // there is no such VM yet
	Changes []Change      // differences from the saved configuration; empty when creating
	// HourlyUSD estimates what the machine type costs while the VM runs. 0
	// means unknown.
	HourlyUSD float64
}

// Replaces reports whether applying the plan may destroy and recreate the VM.
func (p VMPlan) Replaces() bool {
	for _, ch := range p.Changes {
		if ch.Replaces {
			return true
		}
	}
	return false
}

// PlanVM reports what ApplyVM would do with cfg and what it would cost. It
// does not run terraform: apart from the size of the boot disk it compares
// saved configurations, so it will not notice changes made outside vmup.
func (c *Core) PlanVM(ctx context.Context, cfg config.Config) (VMPlan, error) {
	plan, _, err := c.planVM(ctx, cfg, false)
	if err != nil {
		return VMPlan{}, err
	}
	plan.HourlyUSD = c.GCloud.HourlyRate(ctx, plan.Config)
	return plan, ctx.Err()
}

// instanceName is what Compute Engine accepts as an instance name.
var instanceName = regexp.MustCompile(`^[a-z]([-a-z0-9]{0,61}[a-z0-9])?$`)

// bootDisk is the boot disk a VM has; the zero value if there is no such VM.
type bootDisk struct {
	name   string
	sizeGB int
}

// planVM returns the plan for cfg and the boot disk the VM has now. If that
// cannot be read, strict makes it an error; otherwise the plan goes by the
// saved size and the disk returned is empty.
func (c *Core) planVM(ctx context.Context, cfg config.Config, strict bool) (VMPlan, bootDisk, error) {
	plan, old, err := checkVM(cfg)
	if err != nil {
		return VMPlan{}, bootDisk{}, err
	}
	var disk bootDisk
	gone := false
	if !plan.Create {
		// Where it is, not where it may be going.
		disk.name, disk.sizeGB, err = c.GCloud.BootDisk(ctx, old)
		switch {
		case ctx.Err() != nil:
			return VMPlan{}, bootDisk{}, ctx.Err()
		case errors.Is(err, gcloud.ErrInstanceNotFound):
			gone, disk = true, bootDisk{}
		case err != nil && strict:
			return VMPlan{}, bootDisk{}, fmt.Errorf("read the boot disk of VM %s: %w", cfg.VMName, err)
		case err != nil:
			disk = bootDisk{}
		default:
			// Terraform compares with the real disk, too. One that was enlarged
			// elsewhere stays so unless the user asks for another size.
			actual := strconv.Itoa(disk.sizeGB)
			if saved, err := strconv.Atoi(old.BootDiskSize); err == nil && saved < disk.sizeGB && plan.Config.BootDiskSize == old.BootDiskSize {
				plan.Config.BootDiskSize = actual
			}
			old.BootDiskSize = actual
		}
		plan.Changes = changes(old, plan.Config, gone)
	}
	return plan, disk, nil
}

// changes lists what differs between two configurations of a VM. If the VM is
// gone there is nothing to replace.
func changes(old, cfg config.Config, gone bool) []Change {
	var out []Change
	for _, f := range fields(old, cfg) {
		if f.from == f.to {
			continue
		}
		if f.name == "password" {
			f.from, f.to = "(hidden)", "(hidden)"
		}
		out = append(out, Change{Field: f.name, From: f.from, To: f.to, Replaces: f.replaces && !gone})
	}
	return out
}

type field struct {
	name     string
	from, to string
	required bool
	replaces bool
}

func fields(old, cfg config.Config) []field {
	return []field{
		{"username", old.Username, cfg.Username, true, false},
		{"user domain", old.UserDomain, cfg.UserDomain, false, false},
		{"password", old.Password, cfg.Password, false, false},
		{"timestamp", old.Timestamp, cfg.Timestamp, false, true},
		{"project ID", old.ProjectID, cfg.ProjectID, true, true},
		{"image", old.Image, cfg.Image, true, true},
		{"image project", old.ImageProject, cfg.ImageProject, true, true},
		{"region", old.Region, cfg.Region, true, true},
		{"zone", old.Zone, cfg.Zone, true, true},
		{"machine type", old.MachineType, cfg.MachineType, true, false},
		{"boot disk size", old.BootDiskSize, cfg.BootDiskSize, true, !canGrow(old.BootDiskSize, cfg.BootDiskSize)},
		{"port mapping", old.PortMapping, cfg.PortMapping, false, false},
		{"port labels", old.PortLabels, cfg.PortLabels, false, false},
	}
}

// canGrow reports whether a disk can go from one size to the other in place.
// Disks do not shrink.
func canGrow(from, to string) bool {
	a, errA := strconv.Atoi(from)
	b, errB := strconv.Atoi(to)
	return errA == nil && errB == nil && a <= b
}

// checkVM checks cfg and fills in what it leaves out. It returns the plan
// without its changes, and the saved configuration if there is one.
func checkVM(cfg config.Config) (plan VMPlan, old config.Config, err error) {
	if !safeName(cfg.VMName) {
		return VMPlan{}, old, &InvalidConfigError{Field: "VM name", Reason: fmt.Sprintf("%q cannot be used", cfg.VMName)}
	}
	old, err = LoadVM(cfg.VMName)
	var missing *NotFoundError
	create := errors.As(err, &missing)
	if err != nil && !create {
		return VMPlan{}, old, err
	}
	if create && !instanceName.MatchString(cfg.VMName) {
		return VMPlan{}, old, &InvalidConfigError{Field: "VM name",
			Reason: "use at most 63 lowercase letters, digits and hyphens, starting with a letter and not ending with a hyphen"}
	}

	// The timestamp names the VM's network, so an update has to keep it.
	if cfg.Timestamp == "" {
		if cfg.Timestamp = old.Timestamp; create {
			cfg.Timestamp = platform.GenerateTimestamp()
		}
	}
	if cfg.Password == "" {
		if cfg.Password = old.Password; create {
			cfg.Password = platform.GeneratePassword()
		}
	}

	// Only a new VM follows the setting: giving an existing one a service account
	// would stop it.
	if cfg.TailscaleSecret = old.TailscaleSecret; create {
		cfg.TailscaleSecret = config.LoadSettings().TailscaleSecret
	}
	if s := cfg.TailscaleSecret; s != "" && !secretName.MatchString(s) {
		return VMPlan{}, old, &InvalidConfigError{Field: "Tailscale secret", Reason: fmt.Sprintf("%q is not projects/PROJECT/secrets/NAME", s)}
	}

	for _, f := range fields(old, cfg) {
		if f.required && strings.TrimSpace(f.to) == "" {
			return VMPlan{}, old, &InvalidConfigError{Field: f.name, Reason: "it is empty"}
		}
		// The value goes into a quoted string on one line of a tfvars file.
		if strings.ContainsAny(f.to, "\"\r\n") {
			return VMPlan{}, old, &InvalidConfigError{Field: f.name, Reason: "it contains a quote or a line break"}
		}
	}
	cfg.BootDiskSize = strings.TrimSpace(cfg.BootDiskSize)
	if n, err := strconv.Atoi(cfg.BootDiskSize); err != nil || n < 1 {
		return VMPlan{}, old, &InvalidConfigError{Field: "boot disk size", Reason: "use a whole number of GB"}
	}
	return VMPlan{Config: cfg, Create: create}, old, nil
}

// CheckPortMapping returns *InvalidConfigError unless mapping is a list of ports
// as config.Config.PortMapping has it: "8787:8787,8888:80", or empty.
func CheckPortMapping(mapping string) error {
	valid := func(s string) bool {
		n, err := strconv.ParseUint(s, 10, 16)
		return err == nil && n > 0
	}
	if mapping == "" {
		return nil
	}
	for _, pair := range strings.Split(mapping, ",") {
		local, remote, _ := strings.Cut(strings.TrimSpace(pair), ":")
		if !valid(local) || !valid(remote) {
			return &InvalidConfigError{Field: "ports", Reason: fmt.Sprintf("%q is not LOCAL:REMOTE, for example 8787:8787", pair)}
		}
	}
	return nil
}

// portLabel is what a port may be called. The label is in a list, and in a quoted
// string that terraform reads.
var portLabel = regexp.MustCompile(`^[^,:"\\$%\x00-\x1f]{1,40}$`)

// CheckPortLabels returns *InvalidConfigError unless labels are as
// config.Config.PortLabels has them.
func CheckPortLabels(labels string) error {
	if labels == "" {
		return nil
	}
	for _, l := range strings.Split(labels, ",") {
		port, label, _ := strings.Cut(l, ":")
		if CheckPortMapping(port+":"+port) != nil || !portLabel.MatchString(label) {
			return &InvalidConfigError{Field: "port labels",
				Reason: fmt.Sprintf("%q is not a port and up to 40 characters without , : \" \\ $ or %%", l)}
		}
	}
	return nil
}

// ApplyResult is the outcome of ApplyVM.
type ApplyResult struct {
	Config  config.Config
	Created bool   // false if the VM existed and was updated
	Status  string // the instance's status afterwards
	Tunnels []TunnelResult
}

// ApplyVM creates the VM cfg describes, or updates the one of that name, and
// opens its tunnels. An empty timestamp or password is kept from the existing
// VM or generated. A larger boot disk is grown in place. It asks Confirm first,
// and fails rather than replace a VM when the question did not say so.
func (c *Core) ApplyVM(ctx context.Context, cfg config.Config) (ApplyResult, error) {
	plan, _, err := c.planVM(ctx, cfg, false)
	if err != nil {
		return ApplyResult{}, err
	}
	name := cfg.VMName
	q := Question{Action: ActionCreate, VM: name, Plan: &plan, Text: fmt.Sprintf("Create VM '%s'?", name)}
	if !plan.Create {
		q.Action, q.Text = ActionUpdate, fmt.Sprintf("Update VM '%s'?", name)
		if plan.Replaces() {
			q.Text = fmt.Sprintf("Update VM '%s'? This may destroy and recreate it, boot disk included.", name)
		}
	}
	if err := c.confirm(q); err != nil {
		return ApplyResult{}, err
	}
	unlock, err := c.lockVM(name, string(q.Action))
	if err != nil {
		return ApplyResult{}, err
	}
	defer unlock()

	res := ApplyResult{Config: plan.Config, Created: plan.Create, Status: statusUnknown}
	if err := c.checkAuth(ctx, func(text string) { c.step(name, text) }); err != nil {
		return res, err
	}
	// Another process may have got in between the question and the lock, or the
	// boot disk may not have been readable before. Going ahead could then replace
	// a VM the user was not asked about.
	now, disk, err := c.planVM(ctx, cfg, true)
	if err != nil {
		return ApplyResult{}, err
	}
	if now.Create != plan.Create || !slices.Equal(now.Changes, plan.Changes) {
		return ApplyResult{}, fmt.Errorf("VM %s is not as it was when this change was planned; try again", name)
	}
	cfg = plan.Config
	cfg.BootDiskSize = now.Config.BootDiskSize
	res.Config = cfg
	if !plan.Create {
		// The ports may change, and the VM may restart.
		c.Tunnels.StopAll(name)
	}

	// Most versions of the Google provider replace a VM to change the size of
	// its boot disk, and a VM stays on the version it was created with. All of
	// them read the size from the disk first, and find nothing to do if it has
	// been changed already.
	grown := false
	if size, _ := strconv.Atoi(cfg.BootDiskSize); disk.name != "" && size > disk.sizeGB && !plan.Replaces() {
		c.step(name, fmt.Sprintf("Growing the boot disk from %d to %d GB...", disk.sizeGB, size))
		if err := c.GCloud.GrowDisk(ctx, cfg, disk.name, size); err != nil {
			return res, err
		}
		grown = true
	}

	dir := config.ProjectDir(name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return res, fmt.Errorf("create project dir: %w", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(assets.MainTF), 0o644); err != nil {
		return res, fmt.Errorf("write main.tf: %w", err)
	}
	if err := config.WriteTFVars(tfvarsPath(name), cfg); err != nil {
		return res, fmt.Errorf("write tfvars: %w", err)
	}

	c.step(name, "Checking Terraform installation...")
	execPath, err := c.InstallTerraform(ctx)
	if err != nil {
		return res, err
	}
	c.step(name, "Terraform: "+execPath)

	keep := filepath.Join(dir, keepVMFile)
	defer os.Remove(keep) // or DestroyVM could not destroy it
	if plan.Replaces() {
		err = removeFile(keep)
	} else {
		err = os.WriteFile(keep, []byte(assets.KeepVMTF), 0o644)
	}
	if err != nil {
		return res, fmt.Errorf("protect the VM from being replaced: %w", err)
	}

	err = c.withTerraform(Output{VM: name}, dir, execPath, func(ws Workspace) error {
		c.step(name, "Running terraform init...")
		if err := ws.Init(ctx); err != nil {
			return &TerraformError{Step: "init", Err: err}
		}
		c.step(name, "Running terraform apply...")
		if err := ws.Apply(ctx); err != nil {
			if !plan.Replaces() && strings.Contains(err.Error(), "prevent_destroy") {
				return fmt.Errorf("terraform would have destroyed VM %s and created it anew, so it was stopped and the VM is kept: %w",
					name, &TerraformError{Step: "apply", Err: err})
			}
			return &TerraformError{Step: "apply", Err: err}
		}
		return nil
	})
	if err != nil {
		return res, err
	}

	res.Status = c.GCloud.InstanceStatus(ctx, cfg)
	if err := ctx.Err(); err != nil {
		return res, err
	}
	if res.Status != statusRunning {
		if grown {
			c.step(name, growsAtStart)
		}
		c.step(name, fmt.Sprintf("Instance is %s — skipping tunnel setup.", res.Status))
		return res, nil
	}
	if err := c.waitForSSH(ctx, cfg); err != nil {
		var ssh *SSHError
		if !errors.As(err, &ssh) {
			return res, err
		}
		c.emit(Warning{VM: name, Text: fmt.Sprintf("SSH readiness check failed: %v", ssh.Err)})
		if grown {
			c.step(name, growsAtStart)
		}
		c.step(name, "Attempting tunnels anyway...")
	} else if grown {
		c.step(name, "Growing the filesystem on the boot disk...")
		if err := c.GCloud.GrowRootFilesystem(ctx, cfg); err != nil {
			if ctx.Err() != nil {
				return res, ctx.Err()
			}
			c.emit(Warning{VM: name, Text: err.Error()})
			c.step(name, growsAtStart)
		}
	}
	res.Tunnels, err = c.openTunnels(ctx, cfg, cfg.PortMappings())
	return res, err
}

// growsAtStart is true of the public images, and of those made from them.
const growsAtStart = "The boot disk has grown. The VM should make use of the new space when it next starts."

// keepVMFile makes terraform refuse to destroy the VM while it is in the VM's
// directory. Terraform merges files with such names into the others.
const keepVMFile = "keep_vm_override.tf"

func removeFile(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// withTerraform opens dir and runs fn, passing terraform's output to Events in
// copies of event.
func (c *Core) withTerraform(event Output, dir, execPath string, fn func(Workspace) error) error {
	out := NewLineWriter(func(line string, replace bool) {
		event.Line, event.Replace = line, replace
		c.emit(event)
	})
	defer out.Flush()
	ws, err := c.Terraform.Open(dir, execPath, out)
	if err != nil {
		return fmt.Errorf("create runner: %w", err)
	}
	return fn(ws)
}

// StartResult is the outcome of StartVM.
type StartResult struct {
	AlreadyRunning bool
	Tunnels        []TunnelResult
}

// StartVM starts the instance if it is not running, waits until it accepts SSH
// connections, and opens its tunnels. A tunnel that fails does not fail the
// operation: see each TunnelResult.
func (c *Core) StartVM(ctx context.Context, name string) (StartResult, error) {
	cfg, err := LoadVM(name)
	if err != nil {
		return StartResult{}, err
	}
	res := StartResult{AlreadyRunning: c.GCloud.InstanceStatus(ctx, cfg) == statusRunning}
	if err := ctx.Err(); err != nil {
		return res, err
	}
	if !res.AlreadyRunning {
		c.step(name, "Starting instance...")
		if err := c.GCloud.StartInstance(ctx, cfg); err != nil {
			return res, err
		}
		c.step(name, "Instance started.")
	}
	res.Tunnels, err = c.connect(ctx, cfg, cfg.PortMappings())
	return res, err
}

// StopVM closes the VM's tunnels and stops the instance. Its disks are kept.
func (c *Core) StopVM(ctx context.Context, name string) error {
	cfg, err := LoadVM(name)
	if err != nil {
		return err
	}
	c.Tunnels.StopAll(name)
	c.step(name, "Stopping instance...")
	if err := c.GCloud.StopInstance(ctx, cfg); err != nil {
		return err
	}
	c.step(name, "Instance stopped.")
	return nil
}

// StopResult is what StopAll did to one VM.
type StopResult struct {
	VM      string
	Stopped bool   // it was running and has been stopped
	Status  string // its status beforehand
	Err     error  // why it could not be stopped, or its status not read
}

// StopAll closes every tunnel and stops every running instance, across all
// projects. It asks Confirm first. One VM failing does not stop the rest or
// fail the operation, so check each StopResult.
func (c *Core) StopAll(ctx context.Context) ([]StopResult, error) {
	if err := c.confirm(Question{Action: ActionStopAll,
		Text: "Stop all tunnels and instances, across all projects?"}); err != nil {
		return nil, err
	}
	cfgs := loadVMs()
	for _, cfg := range cfgs {
		c.Tunnels.StopAll(cfg.VMName)
		c.step(cfg.VMName, "Stopped tunnels for "+cfg.VMName)
	}
	vms, err := c.describe(ctx, cfgs)
	if err != nil {
		return nil, err
	}
	var results []StopResult
	for _, vm := range vms {
		name := vm.Config.VMName
		r := StopResult{VM: name, Status: vm.Status, Err: vm.StatusErr}
		switch {
		case ctx.Err() != nil:
			return results, ctx.Err()
		case vm.StatusErr != nil:
			c.emit(Warning{VM: name, Text: fmt.Sprintf("%s may still be running: could not read its status: %v", name, vm.StatusErr)})
		case vm.Status == statusRunning:
			c.step(name, fmt.Sprintf("Stopping instance %s...", name))
			if r.Err = c.GCloud.StopInstance(ctx, vm.Config); r.Err != nil {
				c.emit(Warning{VM: name, Text: fmt.Sprintf("failed to stop %s: %v", name, r.Err)})
			} else {
				r.Stopped = true
				c.step(name, fmt.Sprintf("Instance %s stopped.", name))
			}
		}
		results = append(results, r)
	}
	return results, ctx.Err()
}

// DestroyVM closes the VM's tunnels, destroys everything terraform created for
// it, and forgets it. It asks Confirm first.
func (c *Core) DestroyVM(ctx context.Context, name string) error {
	if _, err := LoadVM(name); err != nil {
		return err
	}
	if err := c.confirm(Question{Action: ActionDestroy, VM: name,
		Text: fmt.Sprintf("Destroy VM '%s' and all resources? This cannot be undone.", name)}); err != nil {
		return err
	}
	unlock, err := c.lockVM(name, string(ActionDestroy))
	if err != nil {
		return err
	}
	defer unlock()
	if _, err := LoadVM(name); err != nil {
		return err // another process destroyed it before we got the lock
	}

	c.Tunnels.StopAll(name)
	if err := c.checkAuth(ctx, func(text string) { c.step(name, text) }); err != nil {
		return err
	}
	execPath, err := c.InstallTerraform(ctx)
	if err != nil {
		return err
	}
	dir := config.ProjectDir(name)
	// Left behind if vmup was killed during an update.
	if err := removeFile(filepath.Join(dir, keepVMFile)); err != nil {
		return err
	}
	err = c.withTerraform(Output{VM: name}, dir, execPath, func(ws Workspace) error {
		c.step(name, "Running terraform destroy...")
		if err := ws.Init(ctx); err != nil {
			return &TerraformError{Step: "init", Err: err}
		}
		if err := ws.Destroy(ctx); err != nil {
			return &TerraformError{Step: "destroy", Err: err}
		}
		return nil
	})
	if err != nil {
		return err
	}

	c.step(name, "Cleaning up project directory...")
	if err := os.RemoveAll(dir); err != nil {
		c.emit(Warning{VM: name, Text: fmt.Sprintf("could not remove %s: %v", dir, err)})
	}
	return nil
}
