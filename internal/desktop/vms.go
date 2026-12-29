package desktop

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/vindhyadatascience/vmup/internal/config"
	"github.com/vindhyadatascience/vmup/internal/core"
	"github.com/vindhyadatascience/vmup/internal/platform"
)

// VMConfig is what the user chooses about a VM.
type VMConfig struct {
	Name         string `json:"name"`
	Username     string `json:"username"`
	UserDomain   string `json:"userDomain"` // email domain of the user, who is given access
	Project      string `json:"project"`
	Image        string `json:"image"`
	ImageProject string `json:"imageProject"`
	Region       string `json:"region"`
	Zone         string `json:"zone"`
	MachineType  string `json:"machineType"`
	BootDiskGB   string `json:"bootDiskGB"`
	Ports        string `json:"ports"`      // "local:remote,..."
	PortLabels   string `json:"portLabels"` // "local:label,...", for those that have one
}

func fromConfig(cfg config.Config) VMConfig {
	return VMConfig{
		Name: cfg.VMName, Username: cfg.Username, UserDomain: cfg.UserDomain, Project: cfg.ProjectID,
		Image: cfg.Image, ImageProject: cfg.ImageProject, Region: cfg.Region, Zone: cfg.Zone,
		MachineType: cfg.MachineType, BootDiskGB: cfg.BootDiskSize, Ports: cfg.PortMapping, PortLabels: cfg.PortLabels,
	}
}

// config returns the configuration to apply. For a VM that exists only what can
// change without replacing it is taken from v.
func (v VMConfig) config(create bool) (config.Config, error) {
	trim := strings.TrimSpace
	cfg := config.Config{
		VMName: trim(v.Name), ProjectID: trim(v.Project), Image: trim(v.Image), ImageProject: trim(v.ImageProject),
		Region: trim(v.Region), Zone: trim(v.Zone),
	}
	saved, err := core.LoadVM(cfg.VMName)
	switch {
	case create && err == nil:
		return cfg, &core.InvalidConfigError{Field: "VM name",
			Reason: fmt.Sprintf("there is a VM '%s' already; edit that one or choose another name", cfg.VMName)}
	case !create && err != nil:
		return cfg, err
	case !create:
		cfg = saved
	}
	cfg.Username, cfg.UserDomain, cfg.MachineType = trim(v.Username), trim(v.UserDomain), trim(v.MachineType)
	cfg.BootDiskSize = trim(v.BootDiskGB)
	cfg.PortMapping, cfg.PortLabels = trim(v.Ports), trim(v.PortLabels)
	if n, err := strconv.Atoi(cfg.BootDiskSize); err != nil || n < 10 {
		return cfg, &core.InvalidConfigError{Field: "boot disk size", Reason: "use a whole number of GB, at least 10"}
	}
	if err := core.CheckPortMapping(cfg.PortMapping); err != nil {
		return cfg, err
	}
	return cfg, core.CheckPortLabels(cfg.PortLabels)
}

// NewVMConfig returns what to suggest for a new VM. The image is left to choose.
func (a *App) NewVMConfig(ctx context.Context) VMConfig {
	v := VMConfig{
		Name:        "instance-" + platform.GenerateTimestamp(),
		Region:      "us-central1",
		Zone:        "us-central1-a",
		MachineType: "e2-highmem-2",
		BootDiskGB:  "20",
		Ports:       "8787:8787",
		PortLabels:  "8787:RStudio",
	}
	var wg sync.WaitGroup
	wg.Go(func() { v.Project = a.core.GCloud.Project(ctx) })
	wg.Go(func() { v.Username, v.UserDomain = a.core.GCloud.Account(ctx) })
	wg.Wait()
	v.Username = cmp.Or(v.Username, platform.DetectUsername())
	return v
}

// EditVMConfig returns the configuration of a VM to edit.
func (a *App) EditVMConfig(ctx context.Context, name string) (VMConfig, error) {
	cfg, err := core.LoadVM(name)
	if err != nil {
		return VMConfig{}, err
	}
	if cfg.UserDomain == "" { // the VM is older than this setting
		_, cfg.UserDomain = a.core.GCloud.Account(ctx)
	}
	return fromConfig(cfg), nil
}

// CurrentProject returns gcloud's current project, or "".
func (a *App) CurrentProject(ctx context.Context) string { return a.core.GCloud.Project(ctx) }

// Zones returns the zones of every region a project can use.
func (a *App) Zones(ctx context.Context, project string) (map[string][]string, error) {
	return a.core.GCloud.Zones(ctx, strings.TrimSpace(project))
}

// Image is an image a VM can be made from.
type Image struct {
	Project string `json:"project"`
	Name    string `json:"name"`
	Family  string `json:"family,omitempty"`
	Arch    string `json:"arch,omitempty"` // such as "X86_64"; empty if not known
}

func newImage(img core.Image) Image {
	return Image{Project: img.Project, Name: img.Name, Family: img.Family, Arch: img.Architecture}
}

// Images are the images to choose from.
type Images struct {
	Own      []Image `json:"own"`              // from the project in the settings
	Standard []Image `json:"standard"`         // published by Google and others
	Notice   string  `json:"notice,omitempty"` // what could not be read, and why
}

// Images lists the images for a new VM. If the image project in the settings
// cannot be used it is cleared there.
func (a *App) Images(ctx context.Context) Images {
	project := core.GetSettings().ImageProject
	var own, standard []core.Image
	var ownErr, standardErr error
	var wg sync.WaitGroup
	if project != "" {
		wg.Go(func() { own, ownErr = a.core.GCloud.Images(ctx, project) })
	}
	wg.Go(func() { standard, standardErr = a.core.GCloud.StandardImages(ctx) })
	wg.Wait()

	out := Images{Own: []Image{}, Standard: []Image{}}
	seen := make(map[string]bool)
	for _, img := range own {
		out.Own = append(out.Own, newImage(img))
		seen[img.Project+"/"+img.Name] = true
	}
	for _, img := range standard {
		if !seen[img.Project+"/"+img.Name] { // the current project's are among them
			out.Standard = append(out.Standard, newImage(img))
		}
	}
	switch {
	case core.IsAccessDenied(ownErr):
		out.Notice = fmt.Sprintf("You have no access to the image project %s, so it was removed from the settings.", project)
		if err := a.SetImageProject(""); err != nil {
			out.Notice = fmt.Sprintf("You have no access to the image project %s. Change it in the settings.", project)
		}
	case ownErr != nil:
		out.Notice = fmt.Sprintf("The images of %s could not be read: %v", project, ownErr)
	case standardErr != nil:
		out.Notice = fmt.Sprintf("The standard images could not be read: %v", standardErr)
	}
	return out
}

// ImageArch returns the architecture of an image, or "" if it is not known.
func (a *App) ImageArch(ctx context.Context, project, image string) (string, error) {
	return a.core.GCloud.ImageArch(ctx, project, image)
}

// MachineType is a kind of machine a zone offers.
type MachineType struct {
	Name      string  `json:"name"`
	CPUs      int     `json:"cpus"`
	MemoryGB  float64 `json:"memoryGB"`
	Arch      string  `json:"arch"`
	HourlyUSD float64 `json:"hourlyUSD"` // an estimate; 0 if not known
	Common    bool    `json:"common"`    // a good choice for most
}

// MachineTypes are the machine types to choose from: the common ones, then the
// others, each from cheap to expensive.
type MachineTypes struct {
	Types  []MachineType `json:"types"`
	Notice string        `json:"notice,omitempty"` // why these are only the common ones
}

// MachineTypes lists the machine types of a zone.
func (a *App) MachineTypes(ctx context.Context, project, zone string) MachineTypes {
	project, zone = strings.TrimSpace(project), strings.TrimSpace(zone)
	var types []core.MachineType
	var err error
	var rates core.Rates
	var wg sync.WaitGroup
	wg.Go(func() { types, err = a.core.GCloud.MachineTypes(ctx, project, zone) })
	wg.Go(func() { rates = a.core.GCloud.Rates(ctx, regionOf(zone)) })
	wg.Wait()

	out := MachineTypes{Types: []MachineType{}}
	if err != nil {
		out.Notice = fmt.Sprintf("The machine types of this zone could not be read, so these are only the common ones: %v", err)
	}
	if len(types) == 0 {
		types = core.CommonMachineTypes
	}
	for _, mt := range types {
		gb := float64(mt.MemoryMB) / 1024
		out.Types = append(out.Types, MachineType{
			Name: mt.Name, CPUs: mt.GuestCpus, MemoryGB: gb, Arch: mt.Arch(),
			HourlyUSD: core.HourlyUSD(mt.Name, mt.GuestCpus, gb, rates),
			Common:    slices.ContainsFunc(core.CommonMachineTypes, func(c core.MachineType) bool { return c.Name == mt.Name }),
		})
	}
	first := func(yes bool) int {
		if yes {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(out.Types, func(x, y MachineType) int {
		return cmp.Or(
			cmp.Compare(first(x.Common), first(y.Common)),
			cmp.Compare(first(x.HourlyUSD > 0), first(y.HourlyUSD > 0)),
			cmp.Compare(x.HourlyUSD, y.HourlyUSD),
			cmp.Compare(x.CPUs, y.CPUs),
			cmp.Compare(x.MemoryGB, y.MemoryGB))
	})
	return out
}

// regionOf returns the region of a zone: us-central1-a is in us-central1.
func regionOf(zone string) string {
	if i := strings.LastIndex(zone, "-"); i > 0 {
		return zone[:i]
	}
	return zone
}

// VMPlan says what ApplyVM would do.
type VMPlan struct {
	Config    VMConfig `json:"config"`
	Create    bool     `json:"create"`
	Changes   []Change `json:"changes"`   // empty when creating
	Replaces  bool     `json:"replaces"`  // it may destroy the VM and create it anew
	HourlyUSD float64  `json:"hourlyUSD"` // an estimate for the machine; 0 if not known
}

// Change is one setting that would change.
type Change struct {
	Field string `json:"field"`
	From  string `json:"from"`
	To    string `json:"to"`
}

func changesOf(p *core.VMPlan) []Change {
	out := []Change{}
	for _, ch := range p.Changes {
		out = append(out, Change{Field: ch.Field, From: ch.From, To: ch.To})
	}
	return out
}

// PlanVM reports what creating or updating a VM as v says would do, or why v
// cannot be used.
func (a *App) PlanVM(ctx context.Context, v VMConfig, create bool) (VMPlan, error) {
	cfg, err := v.config(create)
	if err != nil {
		return VMPlan{}, err
	}
	p, err := a.core.PlanVM(ctx, cfg)
	if err != nil {
		return VMPlan{}, err
	}
	return VMPlan{Config: fromConfig(cfg), Create: p.Create, Changes: changesOf(&p), Replaces: p.Replaces(), HourlyUSD: p.HourlyUSD}, nil
}

// ApplyVM carries out a plan from PlanVM that the user has approved. It asks
// again only if it would now change something the plan does not say.
func (a *App) ApplyVM(plan VMPlan) (int, error) {
	cfg, err := plan.Config.config(plan.Create)
	if err != nil {
		return 0, err
	}
	title := "Update " + cfg.VMName
	if plan.Create {
		title = "Create " + cfg.VMName
	}
	return a.start(target{vm: cfg.VMName}, title, func(ctx context.Context, c *core.Core, _ *operation) error {
		ask := c.Confirm
		c.Confirm = func(q core.Question) bool {
			if q.Plan != nil {
				// Without changes it finishes what an earlier attempt began.
				now := changesOf(q.Plan)
				if q.Plan.Create && plan.Create || !q.Plan.Create && (len(now) == 0 || !plan.Create && slices.Equal(now, plan.Changes)) {
					return true
				}
			}
			return ask(q)
		}
		res, err := c.ApplyVM(ctx, cfg)
		if err != nil {
			return err
		}
		return tunnelsError(res.Tunnels)
	})
}

// DestroyVM asks first, then deletes a VM and its boot disk.
func (a *App) DestroyVM(name string) (int, error) {
	return a.start(target{vm: name}, "Destroy "+name, func(ctx context.Context, c *core.Core, _ *operation) error {
		return c.DestroyVM(ctx, name)
	})
}

// VMInfo is what the list of VMs does not say about a VM.
type VMInfo struct {
	Config     VMConfig `json:"config"`
	Password   string   `json:"password"`   // for services on the VM, such as RStudio
	SSHCommand string   `json:"sshCommand"` // opens a shell on the VM
}

// VMInfo returns a VM's saved configuration and password.
func (a *App) VMInfo(name string) (VMInfo, error) {
	cfg, err := core.LoadVM(name)
	if err != nil {
		return VMInfo{}, err
	}
	cmd, err := core.SSHCommand(name)
	if err != nil {
		return VMInfo{}, err
	}
	return VMInfo{Config: fromConfig(cfg), Password: cfg.Password, SSHCommand: strings.Join(cmd.Args, " ")}, nil
}

// OpenSSH opens a shell on a VM in a window of the terminal with the given ID,
// or of the preferred one if it is empty.
func (a *App) OpenSSH(name, terminal string) error {
	if err := a.core.CheckGCloud(); err != nil {
		return err
	}
	cmd, err := core.SSHCommand(name)
	if err != nil {
		return err
	}
	return a.openTerminal(terminal, cmd)
}

// OpenTunnelShell is OpenSSH through the VM's transfer tunnel, which it opens
// first if there is none. The shell uses plain ssh instead of gcloud.
func (a *App) OpenTunnelShell(name, terminal string) (int, error) {
	return a.start(target{vm: name, tunnels: true}, "Open a shell through a tunnel to "+name, func(ctx context.Context, c *core.Core, _ *operation) error {
		t, err := c.OpenTransferTunnel(ctx, name)
		if err != nil {
			return err
		}
		cmd, err := core.TunnelSSHCommand(name, t.Local)
		if err != nil {
			return err
		}
		return a.openTerminal(terminal, cmd)
	})
}
