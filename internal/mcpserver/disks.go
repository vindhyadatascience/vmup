package mcpserver

import (
	"context"
	"errors"
	"strconv"

	"github.com/vindhyadatascience/vmup/internal/config"
	"github.com/vindhyadatascience/vmup/internal/core"
)

type diskJSON struct {
	Name        string   `json:"name"`
	Status      string   `json:"status"`
	StatusError string   `json:"status_error,omitempty"`
	ProjectID   string   `json:"project_id"`
	Zone        string   `json:"zone"`
	Type        string   `json:"type"`
	SizeGB      string   `json:"size_gb"`
	AttachedTo  []string `json:"attached_to"`
	Mode        string   `json:"mode,omitempty"`
}

func diskOf(d core.Disk) diskJSON {
	out := diskJSON{
		Name: d.Config.Name, Status: d.Status, StatusError: errText(d.StatusErr),
		ProjectID: d.Config.ProjectID, Zone: d.Config.Zone, Type: d.DiskType, SizeGB: d.SizeGB,
		AttachedTo: append([]string{}, d.Users...), Mode: d.Mode,
	}
	if out.Type == "" {
		out.Type = d.Config.DiskType
	}
	if out.SizeGB == "" {
		out.SizeGB = d.Config.SizeGB
	}
	return out
}

type diskPlanJSON struct {
	Name       string  `json:"name"`
	ProjectID  string  `json:"project_id"`
	Zone       string  `json:"zone"`
	Type       string  `json:"type"`
	FromGB     int     `json:"from_gb,omitempty"`
	ToGB       int     `json:"to_gb"`
	MonthlyUSD float64 `json:"estimated_monthly_usd,omitempty"`
}

func diskPlanOf(q core.Question) (any, error) {
	p := q.DiskPlan
	return diskPlanJSON{p.Config.Name, p.Config.ProjectID, p.Config.Zone, p.Config.DiskType, p.FromGB, p.ToGB, p.MonthlyUSD}, nil
}

type diskInput struct {
	Name string `json:"name" jsonschema:"the disk's name"`
}

type diskPlace struct {
	Name      string `json:"name" jsonschema:"the disk's name"`
	ProjectID string `json:"project_id,omitempty" jsonschema:"Google Cloud project; default: gcloud's current project"`
	Zone      string `json:"zone" jsonschema:"the zone; it must be the zone of the VMs that are to use the disk"`
}

func (c *call) diskConfig(ctx context.Context, p diskPlace) config.DiskConfig {
	if p.ProjectID == "" {
		p.ProjectID = c.GCloud.Project(ctx)
	}
	return config.DiskConfig{Name: p.Name, ProjectID: p.ProjectID, Zone: p.Zone}
}

type diskConfirm struct {
	Confirm bool `json:"confirm,omitempty" jsonschema:"go ahead; without this the tool only says what it would do"`
}

func (s *Server) addDiskTools() {
	add(s, tool("disk_list", "List data disks", "List every data disk vmup manages, with its size and the VMs it is attached to.", reads),
		func(ctx context.Context, c *call, _ noInput) (any, error) {
			disks, err := c.ListDisks(ctx)
			if err != nil {
				return nil, err
			}
			out := struct {
				Disks []diskJSON `json:"disks"`
			}{[]diskJSON{}}
			for _, d := range disks {
				out.Disks = append(out.Disks, diskOf(d))
			}
			return out, nil
		})

	type createInput struct {
		diskPlace
		SizeGB int    `json:"size_gb" jsonschema:"at least 10; a disk can grow later but never shrink"`
		Type   string `json:"type,omitempty" jsonschema:"pd-standard, pd-balanced (the default) or pd-ssd"`
		diskConfirm
	}
	add(s, tool("disk_create", "Create a data disk",
		"Create a data disk. It costs money for as long as it exists, attached or not. Returns a dry run unless confirm is true.", changes),
		func(ctx context.Context, c *call, in createInput) (any, error) {
			cfg := c.diskConfig(ctx, in.diskPlace)
			cfg.SizeGB, cfg.DiskType = strconv.Itoa(in.SizeGB), in.Type
			if cfg.DiskType == "" {
				cfg.DiskType = "pd-balanced"
			}
			return c.confirmed(always(in.Confirm), func() (any, error) {
				if err := c.CreateDisk(uninterrupted(ctx), cfg); err != nil {
					return nil, err
				}
				return didf("Disk %s is created. Use disk_attach to attach it to a VM.", in.Name), nil
			}, diskPlanOf)
		})

	add(s, tool("disk_import", "Import a data disk",
		"Put a disk that already exists in Google Cloud under vmup's management. The disk itself is not changed.", changes),
		func(ctx context.Context, c *call, in diskPlace) (any, error) {
			cfg, err := c.ImportDisk(uninterrupted(ctx), c.diskConfig(ctx, in))
			if err != nil {
				return nil, err
			}
			return didf("vmup now manages disk %s (%s GB, %s).", cfg.Name, cfg.SizeGB, cfg.DiskType), nil
		})

	type resizeInput struct {
		diskInput
		SizeGB int `json:"size_gb" jsonschema:"the new size; it must be larger than the current one"`
		diskConfirm
	}
	add(s, tool("disk_resize", "Grow a data disk",
		"Grow a data disk. It cannot be shrunk again, and the filesystem on it has to be grown separately. Returns a dry run unless confirm is true.", changes),
		func(ctx context.Context, c *call, in resizeInput) (any, error) {
			return c.confirmed(always(in.Confirm), func() (any, error) {
				if err := c.ResizeDisk(uninterrupted(ctx), in.Name, in.SizeGB); err != nil {
					return nil, err
				}
				return didf("Disk %s now has %d GB. The filesystem on it still has to be grown, on the VM.", in.Name, in.SizeGB), nil
			}, diskPlanOf)
		})

	type attachInput struct {
		diskInput
		VM         string `json:"vm" jsonschema:"the VM to attach it to"`
		Mode       string `json:"mode,omitempty" jsonschema:"rw (the default), for one VM only, or ro, for any number"`
		Mount      bool   `json:"mount,omitempty" jsonschema:"also mount it, now and at every boot; the VM has to be running. A blank disk is formatted"`
		MountPoint string `json:"mount_point,omitempty" jsonschema:"default: /mnt/disks/ and the disk's name"`
		FSType     string `json:"filesystem,omitempty" jsonschema:"for formatting: ext4 (the default) or xfs"`
		Owner      string `json:"owner,omitempty" jsonschema:"the user on the VM to own the mount point; default: the VM's username"`
		Format     bool   `json:"format,omitempty" jsonschema:"format it even if it already has a filesystem, erasing all data on it; needs confirm"`
		Confirm    bool   `json:"confirm,omitempty" jsonschema:"needed only with format"`
	}
	add(s, tool("disk_attach", "Attach a data disk",
		"Attach a data disk to a VM in the same project and zone and, with mount, mount it. With format, which erases the disk, returns a dry run unless confirm is true.", destroys),
		func(ctx context.Context, c *call, in attachInput) (any, error) {
			opts := core.AttachOptions{Disk: in.Name, VM: in.VM, Mode: in.Mode, Mount: in.Mount,
				MountPoint: in.MountPoint, Format: in.Format, FSType: in.FSType, Owner: in.Owner}
			if vm, err := core.LoadVM(in.VM); err == nil && opts.Owner == "" {
				opts.Owner = vm.Username
			}
			return c.confirmed(always(in.Confirm), func() (any, error) {
				res, err := c.AttachDisk(uninterrupted(ctx), opts)
				if err != nil {
					return nil, err
				}
				return struct {
					Disk      string `json:"disk"`
					VM        string `json:"vm"`
					Attached  bool   `json:"attached"`
					Formatted bool   `json:"formatted"`
					Mounted   bool   `json:"mounted"`
					Device    string `json:"device,omitempty"`
				}{in.Name, in.VM, res.Attached, res.Formatted, res.Mounted, res.Device}, nil
			}, c.diskPlan(ctx, "erases", in.Name))
		})

	type detachInput struct {
		diskInput
		VM string `json:"vm,omitempty" jsonschema:"the VM to detach it from; default: every VM it is attached to"`
	}
	add(s, tool("disk_detach", "Detach a data disk",
		"Unmount a data disk and detach it from a VM. Its data is kept. Programs using it on the VM will fail.", changes),
		func(ctx context.Context, c *call, in detachInput) (any, error) {
			if in.VM != "" {
				if err := c.DetachDisk(ctx, in.Name, in.VM); err != nil {
					return nil, err
				}
				return didf("Disk %s is detached from %s.", in.Name, in.VM), nil
			}
			results, err := c.DetachDiskFromAll(ctx, in.Name)
			if err != nil {
				return nil, err
			}
			var errs []error
			vms := []string{}
			for _, r := range results {
				if r.Err != nil {
					errs = append(errs, r.Err)
				} else {
					vms = append(vms, r.VM)
				}
			}
			if err := errors.Join(errs...); err != nil {
				return nil, err
			}
			return map[string]any{"disk": in.Name, "detached_from": vms}, nil
		})

	type deleteInput struct {
		diskInput
		diskConfirm
	}
	add(s, tool("disk_delete", "Delete a data disk",
		"Permanently delete a data disk and all data on it. It must be detached first. Cannot be undone. Returns a dry run unless confirm is true.", destroys),
		func(ctx context.Context, c *call, in deleteInput) (any, error) {
			return c.confirmed(always(in.Confirm), func() (any, error) {
				if err := c.DeleteDisk(uninterrupted(ctx), in.Name); err != nil {
					return nil, err
				}
				return didf("Disk %s is deleted.", in.Name), nil
			}, c.diskPlan(ctx, "destroys", in.Name))
		})
}

// diskPlan describes the disk an operation would do something to.
func (c *call) diskPlan(ctx context.Context, does, name string) func(core.Question) (any, error) {
	return func(core.Question) (any, error) {
		d, err := c.DiskStatus(ctx, name)
		if err != nil {
			return nil, err
		}
		return map[string]any{does: diskOf(d)}, nil
	}
}
