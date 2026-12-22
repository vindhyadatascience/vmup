package desktop

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/vindhyadatascience/vmup/internal/config"
	"github.com/vindhyadatascience/vmup/internal/core"
)

// DiskConfig describes a data disk to create or import.
type DiskConfig struct {
	Name    string `json:"name"`
	Project string `json:"project"`
	Zone    string `json:"zone"`
	Type    string `json:"type"` // not needed to import it, and neither is SizeGB
	SizeGB  string `json:"sizeGB"`
}

func (d DiskConfig) config() config.DiskConfig {
	trim := strings.TrimSpace
	return config.DiskConfig{Name: trim(d.Name), ProjectID: trim(d.Project), Zone: trim(d.Zone), DiskType: d.Type, SizeGB: trim(d.SizeGB)}
}

// DiskPlan says what CreateDisk or ResizeDisk would do.
type DiskPlan struct {
	Config     DiskConfig `json:"config"`
	FromGB     int        `json:"fromGB"` // 0 when creating
	ToGB       int        `json:"toGB"`
	MonthlyUSD float64    `json:"monthlyUSD"` // a rough estimate; 0 if not known
}

func newDiskPlan(p core.DiskPlan) DiskPlan {
	c := p.Config
	return DiskPlan{
		Config: DiskConfig{Name: c.Name, Project: c.ProjectID, Zone: c.Zone, Type: c.DiskType, SizeGB: c.SizeGB},
		FromGB: p.FromGB, ToGB: p.ToGB, MonthlyUSD: p.MonthlyUSD,
	}
}

// PlanDisk reports what creating a disk would do, or why it cannot be created.
func (a *App) PlanDisk(ctx context.Context, d DiskConfig) (DiskPlan, error) {
	p, err := a.core.PlanCreateDisk(ctx, d.config())
	if err != nil {
		return DiskPlan{}, err
	}
	return newDiskPlan(p), nil
}

// CreateDisk carries out a plan from PlanDisk that the user has approved.
func (a *App) CreateDisk(plan DiskPlan) (int, error) {
	cfg := plan.Config.config()
	return a.start(target{disk: cfg.Name}, "Create disk "+cfg.Name, func(ctx context.Context, c *core.Core, _ *operation) error {
		c.Confirm = func(q core.Question) bool { return q.Action == core.ActionCreateDisk }
		return c.CreateDisk(ctx, cfg)
	})
}

// ImportDisk has vmup manage a disk that exists in Google Cloud.
func (a *App) ImportDisk(d DiskConfig) (int, error) {
	cfg := d.config()
	if err := core.CheckDiskPlace(cfg); err != nil {
		return 0, err
	}
	return a.start(target{disk: cfg.Name}, "Import disk "+cfg.Name, func(ctx context.Context, c *core.Core, _ *operation) error {
		_, err := c.ImportDisk(ctx, cfg)
		return err
	})
}

// PlanResize reports what growing a disk would do, or why it cannot be done.
func (a *App) PlanResize(ctx context.Context, name, sizeGB string) (DiskPlan, error) {
	size, err := strconv.Atoi(strings.TrimSpace(sizeGB))
	if err != nil {
		return DiskPlan{}, &core.InvalidConfigError{Field: "disk size", Reason: "use a whole number of GB"}
	}
	p, err := a.core.PlanResizeDisk(ctx, name, size)
	if err != nil {
		return DiskPlan{}, err
	}
	return newDiskPlan(p), nil
}

// ResizeDisk carries out a plan from PlanResize that the user has approved. It
// asks again only if the disk has another size by now.
func (a *App) ResizeDisk(plan DiskPlan) (int, error) {
	name := plan.Config.Name
	return a.start(target{disk: name}, fmt.Sprintf("Grow disk %s to %d GB", name, plan.ToGB), func(ctx context.Context, c *core.Core, _ *operation) error {
		ask := c.Confirm
		c.Confirm = func(q core.Question) bool {
			return q.DiskPlan != nil && q.DiskPlan.FromGB == plan.FromGB || ask(q)
		}
		return c.ResizeDisk(ctx, name, plan.ToGB)
	})
}

// DeleteDisk asks first, then deletes a disk and its data.
func (a *App) DeleteDisk(name string) (int, error) {
	return a.start(target{disk: name}, "Delete disk "+name, func(ctx context.Context, c *core.Core, _ *operation) error {
		return c.DeleteDisk(ctx, name)
	})
}

// Attachment says how AttachDisk is to attach a disk to a VM.
type Attachment struct {
	Disk     string `json:"disk"`
	VM       string `json:"vm"`
	ReadOnly bool   `json:"readOnly"`
	// Mount also mounts it on the VM, now and at every boot. The rest applies
	// only then.
	Mount      bool   `json:"mount"`
	MountPoint string `json:"mountPoint"` // default /mnt/disks/<disk>
	Format     bool   `json:"format"`     // even if it has a filesystem; a blank disk is formatted anyway
	FSType     string `json:"fsType"`     // "ext4" (the default) or "xfs"
	Owner      string `json:"owner"`      // who is to own the mount point; empty leaves it as it is
}

// AttachDisk attaches a disk to a VM. It asks first if it is to format it.
func (a *App) AttachDisk(at Attachment) (int, error) {
	opts := core.AttachOptions{Disk: at.Disk, VM: at.VM, Mode: "rw", Mount: at.Mount}
	if at.ReadOnly {
		opts.Mode = "ro"
	}
	if at.Mount {
		opts.MountPoint, opts.Format, opts.FSType, opts.Owner = at.MountPoint, at.Format, at.FSType, at.Owner
	}
	if err := opts.Normalize(); err != nil {
		return 0, err
	}
	return a.start(target{vm: at.VM, disk: at.Disk}, fmt.Sprintf("Attach %s to %s", at.Disk, at.VM), func(ctx context.Context, c *core.Core, _ *operation) error {
		_, err := c.AttachDisk(ctx, opts)
		return err
	})
}

// DetachDisk detaches a disk from a VM, or from every VM if vm is empty.
func (a *App) DetachDisk(disk, vm string) (int, error) {
	if vm == "" {
		return a.start(target{disk: disk}, "Detach "+disk+" from all VMs", func(ctx context.Context, c *core.Core, _ *operation) error {
			res, err := c.DetachDiskFromAll(ctx, disk)
			return detachError(res, err)
		})
	}
	return a.start(target{vm: vm, disk: disk}, fmt.Sprintf("Detach %s from %s", disk, vm), func(ctx context.Context, c *core.Core, _ *operation) error {
		return c.DetachDisk(ctx, disk, vm)
	})
}

// DetachDisks detaches several disks from a VM.
func (a *App) DetachDisks(vm string, disks []string) (int, error) {
	if len(disks) == 1 {
		return a.DetachDisk(disks[0], vm)
	}
	return a.start(target{vm: vm}, fmt.Sprintf("Detach %s from %s", count(len(disks), "disk"), vm), func(ctx context.Context, c *core.Core, _ *operation) error {
		res, err := c.DetachDisksFromVM(ctx, vm, disks)
		return detachError(res, err)
	})
}

// detachError sums up what several detachments did.
func detachError(results []core.DetachResult, err error) error {
	if err != nil {
		return err
	}
	failed := 0
	for _, r := range results {
		if r.Err != nil {
			failed++
			err = r.Err
		}
	}
	if failed == 0 || len(results) == 1 {
		return err
	}
	return &partialError{fmt.Sprintf("%d of %d could not be detached", failed, len(results))}
}
