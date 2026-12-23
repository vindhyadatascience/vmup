package cli

import (
	"cmp"
	"context"
	"flag"
	"fmt"
	"io"
	"strconv"

	"github.com/vindhyadatascience/vmup/internal/config"
	"github.com/vindhyadatascience/vmup/internal/core"
)

var diskCommands = []command{
	{name: "disk list", short: "List data disks", setup: diskList},
	{name: "disk create", args: "NAME", min: 1, max: 1, asks: true, short: "Create a data disk", setup: diskCreate},
	{name: "disk import", args: "NAME", min: 1, max: 1, short: "Manage an existing Google Cloud disk with vmup",
		long: "The disk itself is not changed.", setup: diskImport},
	{name: "disk resize", args: "NAME", min: 1, max: 1, asks: true, short: "Grow a data disk",
		long: "A disk cannot shrink again. The filesystem on it is not grown.", setup: diskResize},
	{name: "disk attach", args: "DISK VM", min: 2, max: 2, asks: true, short: "Attach a data disk to a VM and mount it",
		long: `The VM has to be running, unless --no-mount is given. A blank disk is formatted
before it is mounted; one with a filesystem only with --format, which erases it
and asks for confirmation.`,
		setup: diskAttach},
	{name: "disk detach", args: "DISK [VM]", min: 1, max: 2, short: "Unmount and detach a data disk from a VM", setup: diskDetach},
	{name: "disk delete", args: "NAME", min: 1, max: 1, asks: true, short: "Delete a data disk and everything on it",
		long: "It has to be detached first.", setup: diskDelete},
}

type disksJSON struct {
	Disks []diskJSON `json:"disks"`
}

func diskList(a *app, _ *flag.FlagSet) runFunc {
	return func(ctx context.Context, c *core.Core, _ []string) (result, error) {
		disks, err := a.listDisks(ctx, c)
		if err != nil {
			return result{}, err
		}
		return result{disksJSON{disks}, func(w io.Writer) { writeDisks(w, disks) }}, nil
	}
}

// listDisks warns about each disk whose status could not be read.
func (a *app) listDisks(ctx context.Context, c *core.Core) ([]diskJSON, error) {
	disks, err := c.ListDisks(ctx)
	if err != nil {
		return nil, err
	}
	out := []diskJSON{}
	for _, d := range disks {
		out = append(out, toDisk(d))
		a.warnStatus("disk "+d.Config.Name, d.StatusErr)
	}
	return out, nil
}

// savedDiskJSON describes a disk as vmup has just configured it.
type savedDiskJSON struct {
	Disk      string `json:"disk"`
	ProjectID string `json:"project_id"`
	Zone      string `json:"zone"`
	Type      string `json:"type"`
	SizeGB    int    `json:"size_gb"`
}

func savedDisk(cfg config.DiskConfig, did string) result {
	return result{savedDiskJSON{cfg.Name, cfg.ProjectID, cfg.Zone, cfg.DiskType, number(cfg.SizeGB)},
		say("Disk '%s' %s (%s GB, %s).", cfg.Name, did, cfg.SizeGB, cfg.DiskType)}
}

func placeFlags(fs *flag.FlagSet, cfg *config.DiskConfig) {
	fs.StringVar(&cfg.ProjectID, "project", "", "`ID` of the Google Cloud project (default gcloud's current one)")
	fs.StringVar(&cfg.Zone, "zone", defaultZone, "`zone` of the disk; it can only be attached to VMs there")
}

func diskCreate(_ *app, fs *flag.FlagSet) runFunc {
	var cfg config.DiskConfig
	placeFlags(fs, &cfg)
	fs.StringVar(&cfg.DiskType, "type", "pd-balanced", "disk `type`: pd-standard, pd-balanced or pd-ssd")
	size := fs.Int("size", 50, "size in `GB`")
	return func(ctx context.Context, c *core.Core, args []string) (result, error) {
		cfg.Name, cfg.SizeGB = args[0], strconv.Itoa(*size)
		var err error
		if cfg.ProjectID, err = orCurrentProject(ctx, c, cfg.ProjectID); err != nil {
			return result{}, err
		}
		if err := c.CreateDisk(ctx, cfg); err != nil {
			return result{}, err
		}
		return savedDisk(cfg, "created"), nil
	}
}

func diskImport(_ *app, fs *flag.FlagSet) runFunc {
	var cfg config.DiskConfig
	placeFlags(fs, &cfg)
	return func(ctx context.Context, c *core.Core, args []string) (result, error) {
		cfg.Name = args[0]
		var err error
		if cfg.ProjectID, err = orCurrentProject(ctx, c, cfg.ProjectID); err != nil {
			return result{}, err
		}
		saved, err := c.ImportDisk(ctx, cfg)
		if err != nil {
			return result{}, err
		}
		return savedDisk(saved, "imported"), nil
	}
}

func diskResize(_ *app, fs *flag.FlagSet) runFunc {
	size := fs.Int("size", 0, "new size in `GB`; required")
	return func(ctx context.Context, c *core.Core, args []string) (result, error) {
		if *size <= 0 {
			return result{}, &usageError{"--size is required", "disk resize"}
		}
		if err := c.ResizeDisk(ctx, args[0], *size); err != nil {
			return result{}, err
		}
		cfg, err := core.LoadDisk(args[0])
		if err != nil {
			return result{}, err
		}
		return savedDisk(cfg, "resized"), nil
	}
}

type attachedJSON struct {
	Disk       string `json:"disk"`
	VM         string `json:"vm"`
	Attached   bool   `json:"attached"`
	Formatted  bool   `json:"formatted"`
	Mounted    bool   `json:"mounted"`
	MountPoint string `json:"mount_point,omitempty"`
}

func diskAttach(_ *app, fs *flag.FlagSet) runFunc {
	var opts core.AttachOptions
	fs.StringVar(&opts.Mode, "mode", "rw", "`mode`: rw, for one VM only, or ro, for any number of them")
	noMount := fs.Bool("no-mount", false, "only attach it")
	fs.StringVar(&opts.MountPoint, "mount-point", "", "`directory` on the VM (default /mnt/disks/DISK)")
	fs.BoolVar(&opts.Format, "format", false, "format the disk even if it has a filesystem, erasing its data")
	fs.StringVar(&opts.FSType, "fs", "ext4", "`filesystem` when formatting: ext4 or xfs")
	fs.StringVar(&opts.Owner, "owner", "", "`user` to own the mount point (default the VM's user)")
	return func(ctx context.Context, c *core.Core, args []string) (result, error) {
		opts.Disk, opts.VM, opts.Mount = args[0], args[1], !*noMount
		if opts.Mount {
			opts.MountPoint = cmp.Or(opts.MountPoint, "/mnt/disks/"+opts.Disk)
			if vm, err := core.LoadVM(opts.VM); err == nil {
				opts.Owner = cmp.Or(opts.Owner, vm.Username)
			}
		}
		res, err := c.AttachDisk(ctx, opts)
		if !res.Attached {
			return result{}, err
		}
		out := attachedJSON{Disk: opts.Disk, VM: opts.VM, Attached: true, Formatted: res.Formatted, Mounted: res.Mounted}
		text := say("Disk '%s' attached to '%s'.", opts.Disk, opts.VM)
		if res.Mounted {
			out.MountPoint = opts.MountPoint
			text = say("Disk '%s' attached to '%s' and mounted at %s.", opts.Disk, opts.VM, opts.MountPoint)
		}
		return result{out, text}, err
	}
}

type detachedJSON struct {
	Disk     string `json:"disk"`
	VM       string `json:"vm"`
	Detached bool   `json:"detached"`
	Error    string `json:"error,omitempty"`
}

type detachedAllJSON struct {
	Results []detachedJSON `json:"results"`
}

func diskDetach(_ *app, fs *flag.FlagSet) runFunc {
	all := fs.Bool("all", false, "detach it from every VM")
	return func(ctx context.Context, c *core.Core, args []string) (result, error) {
		if *all == (len(args) == 2) {
			return result{}, &usageError{"give either the name of a VM or --all", "disk detach"}
		}
		disk := args[0]
		if !*all {
			if err := c.DetachDisk(ctx, disk, args[1]); err != nil {
				return result{}, err
			}
			return result{detachedJSON{Disk: disk, VM: args[1], Detached: true}, say("Disk '%s' detached from '%s'.", disk, args[1])}, nil
		}
		rs, err := c.DetachDiskFromAll(ctx, disk)
		if err != nil && rs == nil {
			return result{}, err
		}
		out, failed := []detachedJSON{}, 0
		for _, r := range rs {
			out = append(out, detachedJSON{r.Disk, r.VM, r.Err == nil, errText(r.Err)})
			if r.Err != nil {
				failed++
			}
		}
		if err == nil && failed == 1 && len(rs) == 1 {
			err = rs[0].Err
		} else if err == nil && failed > 0 {
			err = fmt.Errorf("could not detach disk '%s' from %d of %d VMs", disk, failed, len(rs))
		}
		return result{detachedAllJSON{out}, say("Disk '%s' detached from %d VM(s).", disk, len(rs)-failed)}, err
	}
}

type deletedJSON struct {
	Disk    string `json:"disk"`
	Deleted bool   `json:"deleted"`
}

func diskDelete(*app, *flag.FlagSet) runFunc {
	return func(ctx context.Context, c *core.Core, args []string) (result, error) {
		if err := c.DeleteDisk(ctx, args[0]); err != nil {
			return result{}, err
		}
		return result{deletedJSON{args[0], true}, say("Disk '%s' deleted.", args[0])}, nil
	}
}
