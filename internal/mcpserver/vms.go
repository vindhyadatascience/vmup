package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/vindhyadatascience/vmup/internal/config"
	"github.com/vindhyadatascience/vmup/internal/core"
	"github.com/vindhyadatascience/vmup/internal/platform"
)

type noInput struct{}

type vmInput struct {
	Name string `json:"name" jsonschema:"the VM's name"`
}

type vmJSON struct {
	Name         string             `json:"name"`
	Status       string             `json:"status"`
	StatusError  string             `json:"status_error,omitempty"`
	ProjectID    string             `json:"project_id"`
	Zone         string             `json:"zone"`
	MachineType  string             `json:"machine_type"`
	Image        string             `json:"image"`
	ImageProject string             `json:"image_project"`
	BootDiskGB   string             `json:"boot_disk_gb"`
	PortMapping  string             `json:"port_mapping"`
	Username     string             `json:"username"`
	UserDomain   string             `json:"user_domain,omitempty"`
	Password     string             `json:"password,omitempty"`
	Disks        []attachedDiskJSON `json:"disks"`
	Tunnels      []tunnelJSON       `json:"tunnels"`
}

type attachedDiskJSON struct {
	Name   string `json:"name"`
	SizeGB string `json:"size_gb"`
	Mode   string `json:"mode"`
}

// vmOf leaves out the password.
func vmOf(vm core.VM) vmJSON {
	out := configOf(vm.Config)
	out.Status, out.StatusError = vm.Status, errText(vm.StatusErr)
	for _, d := range vm.Disks {
		out.Disks = append(out.Disks, attachedDiskJSON{d.Config.Name, d.SizeGB, d.Mode})
	}
	out.Tunnels = tunnelsOf(vm.Tunnels)
	return out
}

func configOf(cfg config.Config) vmJSON {
	return vmJSON{
		Name: cfg.VMName, ProjectID: cfg.ProjectID, Zone: cfg.Zone, MachineType: cfg.MachineType,
		Image: cfg.Image, ImageProject: cfg.ImageProject, BootDiskGB: cfg.BootDiskSize, PortMapping: cfg.PortMapping,
		Username: cfg.Username, UserDomain: cfg.UserDomain,
		Disks: []attachedDiskJSON{}, Tunnels: []tunnelJSON{},
	}
}

// vmSettings are the settings of a VM to create or change.
type vmSettings struct {
	Name         string `json:"name" jsonschema:"the VM's name: lowercase letters, digits and hyphens"`
	ProjectID    string `json:"project_id,omitempty" jsonschema:"Google Cloud project; default for a new VM: gcloud's current project"`
	Zone         string `json:"zone,omitempty" jsonschema:"default for a new VM: us-central1-a"`
	MachineType  string `json:"machine_type,omitempty" jsonschema:"see machine_type_list; default for a new VM: e2-highmem-2"`
	Image        string `json:"image,omitempty" jsonschema:"the boot image's name, from image_list; required for a new VM"`
	ImageProject string `json:"image_project,omitempty" jsonschema:"the project image_list gives for the image; required for a new VM"`
	BootDiskGB   int    `json:"boot_disk_gb,omitempty" jsonschema:"default for a new VM: 20; an existing VM's disk grows in place and cannot shrink again without recreating the VM"`
	PortMapping  string `json:"port_mapping,omitempty" jsonschema:"tunnels as comma-separated local:remote ports, or none; default for a new VM: 8787:8787, for RStudio"`
	Username     string `json:"username,omitempty" jsonschema:"account on the VM; default: the name in the user's Google account"`
	UserDomain   string `json:"user_domain,omitempty" jsonschema:"email domain of the Google account allowed to connect; default: the user's own"`
}

// apply returns cfg with the given settings changed.
func (v vmSettings) apply(cfg config.Config) config.Config {
	cfg.VMName = v.Name
	for _, f := range []struct {
		to   *string
		from string
	}{
		{&cfg.ProjectID, v.ProjectID}, {&cfg.Zone, v.Zone}, {&cfg.MachineType, v.MachineType},
		{&cfg.Image, v.Image}, {&cfg.ImageProject, v.ImageProject},
		{&cfg.Username, v.Username}, {&cfg.UserDomain, v.UserDomain},
	} {
		if f.from != "" {
			*f.to = f.from
		}
	}
	if v.BootDiskGB != 0 {
		cfg.BootDiskSize = strconv.Itoa(v.BootDiskGB)
	}
	switch v.PortMapping {
	case "":
	case "none":
		cfg.PortMapping = ""
	default:
		cfg.PortMapping = v.PortMapping
	}
	if v.Zone != "" {
		// us-central1-a is in us-central1.
		if i := strings.LastIndex(v.Zone, "-"); i > 0 {
			cfg.Region = v.Zone[:i]
		}
	}
	return cfg
}

// newVM returns the configuration of a VM to create, with defaults filled in.
func (c *call) newVM(ctx context.Context, v vmSettings) config.Config {
	cfg := config.Config{
		Region: "us-central1", Zone: "us-central1-a", MachineType: "e2-highmem-2",
		BootDiskSize: "20", PortMapping: "8787:8787",
	}
	if v.ProjectID == "" {
		cfg.ProjectID = c.GCloud.Project(ctx)
	}
	if v.Username == "" || v.UserDomain == "" {
		cfg.Username, cfg.UserDomain = c.GCloud.Account(ctx)
		if cfg.Username == "" {
			cfg.Username = platform.DetectUsername()
		}
	}
	return v.apply(cfg)
}

type changeJSON struct {
	Setting       string `json:"setting"`
	From          string `json:"from"`
	To            string `json:"to"`
	MayRecreateVM bool   `json:"may_recreate_vm,omitempty"`
}

type vmPlanJSON struct {
	Action     string       `json:"action"` // "create", "update" or "none"
	VM         vmJSON       `json:"vm"`
	Changes    []changeJSON `json:"changes,omitempty"`
	HourlyUSD  float64      `json:"estimated_hourly_usd,omitempty"`
	Cost       string       `json:"cost"`
	Recreates  bool         `json:"may_recreate_vm,omitempty"`
	DataNotice string       `json:"warning,omitempty"`
}

func (c *call) planVM(ctx context.Context, cfg config.Config) (vmPlanJSON, error) {
	plan, err := c.PlanVM(ctx, cfg)
	if err != nil {
		return vmPlanJSON{}, err
	}
	out := vmPlanJSON{Action: "create", VM: configOf(plan.Config), HourlyUSD: plan.HourlyUSD, Recreates: plan.Replaces(),
		Cost: "The hourly estimate covers the machine while it runs, not disks or network traffic."}
	if plan.HourlyUSD == 0 {
		out.Cost = "No price estimate is available for this machine type."
	}
	if !plan.Create {
		out.Action = "update"
		if len(plan.Changes) == 0 {
			out.Action = "none"
		}
	}
	for _, ch := range plan.Changes {
		out.Changes = append(out.Changes, changeJSON{ch.Field, ch.From, ch.To, ch.Replaces})
	}
	if out.Recreates {
		out.DataNotice = "This may destroy the VM and create it anew, losing everything on its boot disk. " +
			"If the user accepts that, set allow_recreate: true along with confirm: true."
	}
	return out, nil
}

func (s *Server) addVMTools() {
	add(s, tool("vm_list", "List VMs", "List every VM vmup manages, with its status, data disks and open tunnels.", reads),
		func(ctx context.Context, c *call, _ noInput) (any, error) {
			vms, err := c.ListVMs(ctx)
			if err != nil {
				return nil, err
			}
			out := struct {
				VMs []vmJSON `json:"vms"`
			}{[]vmJSON{}}
			for _, vm := range vms {
				out.VMs = append(out.VMs, vmOf(vm))
			}
			return out, nil
		})

	type statusInput struct {
		vmInput
		ShowPassword bool `json:"show_password,omitempty" jsonschema:"include the password for services on the VM such as RStudio; only if the user asks for it"`
	}
	add(s, tool("vm_status", "VM status", "Show one VM's status, settings, data disks and open tunnels.", reads),
		func(ctx context.Context, c *call, in statusInput) (any, error) {
			vm, err := c.VMStatus(ctx, in.Name)
			if err != nil {
				return nil, err
			}
			out := vmOf(vm)
			if in.ShowPassword {
				out.Password = vm.Config.Password
			}
			return out, nil
		})

	add(s, tool("vm_plan", "Plan a VM", "Show what vm_create or vm_update would do with these settings and roughly what the VM would cost. Changes nothing.", reads),
		func(ctx context.Context, c *call, in vmSettings) (any, error) {
			cfg, err := core.LoadVM(in.Name)
			var missing *core.NotFoundError
			switch {
			case errors.As(err, &missing):
				cfg = c.newVM(ctx, in)
			case err != nil:
				return nil, err
			default:
				cfg = in.apply(cfg)
			}
			return c.planVM(ctx, cfg)
		})

	type createInput struct {
		vmSettings
		Confirm bool `json:"confirm,omitempty" jsonschema:"create it; without this the tool only says what it would do"`
	}
	add(s, tool("vm_create", "Create a VM",
		"Create a VM and open its tunnels. It costs money from then on. Returns a dry run unless confirm is true. Takes several minutes.", changes),
		func(ctx context.Context, c *call, in createInput) (any, error) {
			if _, err := core.LoadVM(in.Name); err == nil {
				return nil, fmt.Errorf("vmup already manages a VM named %q: use vm_update to change it", in.Name)
			}
			cfg := c.newVM(ctx, in.vmSettings)
			cfg.Password = platform.GeneratePassword()
			return c.applyVM(ctx, cfg, func(q core.Question) bool {
				// Not if another vmup has created it just now.
				return in.Confirm && q.Action == core.ActionCreate
			})
		})

	type updateInput struct {
		vmSettings
		Confirm       bool `json:"confirm,omitempty" jsonschema:"make the change; without this the tool only says what it would do"`
		AllowRecreate bool `json:"allow_recreate,omitempty" jsonschema:"also go ahead if the change may destroy and recreate the VM, losing its boot disk"`
	}
	add(s, tool("vm_update", "Change a VM",
		"Change an existing VM's settings; settings left out stay as they are. The VM may restart. Returns a dry run unless confirm is true. "+
			"Can also repeat a vm_create that failed halfway.", destroys),
		func(ctx context.Context, c *call, in updateInput) (any, error) {
			cfg, err := core.LoadVM(in.Name)
			if err != nil {
				return nil, err
			}
			return c.applyVM(ctx, in.apply(cfg), func(q core.Question) bool {
				return in.Confirm && q.Action == core.ActionUpdate && (in.AllowRecreate || !q.Plan.Replaces())
			})
		})

	add(s, tool("vm_start", "Start a VM",
		"Start a VM, wait until it accepts connections and open its tunnels. A running VM is billed by the hour. Can take a few minutes.", changes),
		func(ctx context.Context, c *call, in vmInput) (any, error) {
			res, err := c.StartVM(ctx, in.Name)
			var ssh *core.SSHError
			if errors.As(err, &ssh) {
				return nil, fmt.Errorf("VM %s is running, and billed, but has no tunnels yet: %w. Try tunnel_start in a minute", in.Name, err)
			}
			if err != nil {
				return nil, err
			}
			return struct {
				Name           string       `json:"name"`
				AlreadyRunning bool         `json:"already_running"`
				Tunnels        []tunnelJSON `json:"tunnels"`
			}{in.Name, res.AlreadyRunning, tunnelResultsOf(res.Tunnels)}, nil
		})

	add(s, tool("vm_stop", "Stop a VM",
		"Close a VM's tunnels and stop it. Programs running on it end; its disks are kept, and still cost a little.", destroys),
		func(ctx context.Context, c *call, in vmInput) (any, error) {
			if err := c.StopVM(ctx, in.Name); err != nil {
				return nil, err
			}
			return didf("VM %s is stopped.", in.Name), nil
		})

	type confirmInput struct {
		Confirm bool `json:"confirm,omitempty" jsonschema:"go ahead; without this the tool only says what it would do"`
	}
	add(s, tool("vm_stop_all", "Stop all VMs",
		"Close every tunnel and stop every running VM vmup manages, in all projects. Returns a dry run unless confirm is true.", destroys),
		func(ctx context.Context, c *call, in confirmInput) (any, error) {
			return c.confirmed(always(in.Confirm), func() (any, error) {
				results, err := c.StopAll(ctx)
				if err != nil {
					return nil, err
				}
				type result struct {
					VM      string `json:"vm"`
					Stopped bool   `json:"stopped"`
					Before  string `json:"status_before"`
					Error   string `json:"error,omitempty"`
				}
				out := struct {
					Results []result `json:"results"`
				}{[]result{}}
				for _, r := range results {
					out.Results = append(out.Results, result{r.VM, r.Stopped, r.Status, errText(r.Err)})
				}
				return out, nil
			}, func(core.Question) (any, error) {
				vms, err := c.ListVMs(ctx)
				if err != nil {
					return nil, err
				}
				statuses := map[string]string{}
				for _, vm := range vms {
					statuses[vm.Config.VMName] = vm.Status
				}
				return map[string]any{"vms": statuses}, nil
			})
		})

	type destroyInput struct {
		vmInput
		confirmInput
	}
	add(s, tool("vm_destroy", "Destroy a VM",
		"Permanently destroy a VM with its boot disk and network. Attached data disks survive. Cannot be undone. Returns a dry run unless confirm is true.", destroys),
		func(ctx context.Context, c *call, in destroyInput) (any, error) {
			cfg, err := core.LoadVM(in.Name)
			if err != nil {
				return nil, err
			}
			c.hide(cfg.Password)
			return c.confirmed(always(in.Confirm), func() (any, error) {
				if err := c.DestroyVM(uninterrupted(ctx), in.Name); err != nil {
					return nil, err
				}
				return didf("VM %s is destroyed.", in.Name), nil
			}, func(core.Question) (any, error) {
				vm, err := c.VMStatus(ctx, in.Name)
				if err != nil {
					return nil, err
				}
				return map[string]any{"destroys": vmOf(vm)}, nil
			})
		})
}

// applyVM creates or updates a VM if answer says so.
func (c *call) applyVM(ctx context.Context, cfg config.Config, answer func(core.Question) bool) (any, error) {
	c.hide(cfg.Password)
	return c.confirmed(answer, func() (any, error) {
		_, before := core.LoadVM(cfg.VMName)
		res, err := c.ApplyVM(uninterrupted(ctx), cfg)
		if err != nil {
			if _, after := core.LoadVM(cfg.VMName); before != nil && after == nil {
				err = fmt.Errorf("%w\n\nThe VM may exist in part. Use vm_update to try again, or vm_destroy to clean up", err)
			}
			return nil, err
		}
		return struct {
			Name     string       `json:"name"`
			Created  bool         `json:"created"`
			Status   string       `json:"status"`
			Username string       `json:"username"`
			Tunnels  []tunnelJSON `json:"tunnels"`
			Note     string       `json:"note"`
		}{res.Config.VMName, res.Created, res.Status, res.Config.Username, tunnelResultsOf(res.Tunnels),
			"Services such as RStudio ask for the username and password. If the user wants the password, use vm_status with show_password."}, nil
	}, func(core.Question) (any, error) { return c.planVM(ctx, cfg) })
}
