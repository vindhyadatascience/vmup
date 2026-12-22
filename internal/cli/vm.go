package cli

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/vindhyadatascience/vmup/internal/config"
	"github.com/vindhyadatascience/vmup/internal/core"
	"github.com/vindhyadatascience/vmup/internal/platform"
)

const defaultZone = "us-central1-a"

var vmCommands = []command{
	{name: "vm list", short: "List VMs with their status, disks and tunnels", setup: vmList},
	{name: "vm status", args: "NAME", min: 1, max: 1, short: "Show one VM", setup: vmStatus},
	{name: "vm create", args: "NAME", min: 1, max: 1, asks: true, short: "Create a VM and open its tunnels",
		long: `If creating a VM failed part-way, run the command again to finish it, or use
'vmup vm destroy' to remove what there is of it.`,
		setup: vmCreate},
	{name: "vm start", args: "NAME", min: 1, max: 1, short: "Start a VM if it is stopped, and open its tunnels", setup: vmStart},
	{name: "vm stop", args: "[NAME]", max: 1, asks: true, short: "Close a VM's tunnels and stop it",
		long: `A stopped VM keeps its disks, which still cost money. Only --all asks for
confirmation.`,
		setup: vmStop},
	{name: "vm destroy", args: "NAME", min: 1, max: 1, asks: true, short: "Destroy a VM and its boot disk",
		long:  "Data disks are kept.",
		setup: vmDestroy},
}

type vmsJSON struct {
	VMs []vmJSON `json:"vms"`
}

func vmList(a *app, _ *flag.FlagSet) runFunc {
	return func(ctx context.Context, c *core.Core, _ []string) (result, error) {
		vms, err := a.listVMs(ctx, c)
		if err != nil {
			return result{}, err
		}
		return result{vmsJSON{vms}, func(w io.Writer) { writeVMs(w, vms) }}, nil
	}
}

// listVMs warns about each VM whose status could not be read.
func (a *app) listVMs(ctx context.Context, c *core.Core) ([]vmJSON, error) {
	vms, err := c.ListVMs(ctx)
	if err != nil {
		return nil, err
	}
	out := []vmJSON{}
	for _, vm := range vms {
		out = append(out, toVM(vm))
		a.warnStatus("VM "+vm.Config.VMName, vm.StatusErr)
	}
	return out, nil
}

func (a *app) warnStatus(what string, err error) {
	if err != nil {
		fmt.Fprintf(a.err, "Warning: could not read the status of %s: %v\n", what, err)
	}
}

func vmStatus(a *app, fs *flag.FlagSet) runFunc {
	password := fs.Bool("show-password", false, "include the password for services on the VM, such as RStudio")
	return func(ctx context.Context, c *core.Core, args []string) (result, error) {
		vm, err := c.VMStatus(ctx, args[0])
		if err != nil {
			return result{}, err
		}
		a.warnStatus("VM "+args[0], vm.StatusErr)
		out := toVM(vm)
		if *password {
			out.Password = vm.Config.Password
		}
		return result{out, func(w io.Writer) { writeVM(w, out) }}, nil
	}
}

type vmCreatedJSON struct {
	VM      string       `json:"vm"`
	Status  string       `json:"status"`
	Tunnels []tunnelJSON `json:"tunnels"`
}

func vmCreate(_ *app, fs *flag.FlagSet) runFunc {
	var cfg config.Config
	fs.StringVar(&cfg.ProjectID, "project", "", "`ID` of the Google Cloud project (default gcloud's current one)")
	fs.StringVar(&cfg.Zone, "zone", defaultZone, "`zone` to create it in")
	fs.StringVar(&cfg.MachineType, "machine-type", "e2-highmem-2", "machine `type`")
	image := fs.String("image", "", "`image` name or family, or PROJECT/NAME (default the first one in the image project setting)")
	size := fs.Int("boot-disk-size", 20, "size of the boot disk in `GB`")
	fs.StringVar(&cfg.PortMapping, "ports", "8787:8787", "ports to tunnel, as `LOCAL:REMOTE,...`; empty for none")
	fs.StringVar(&cfg.Username, "username", "", "`user` to create on the VM (default from the gcloud account)")
	fs.StringVar(&cfg.UserDomain, "user-domain", "", "email `domain` of the user, who is given access (default from the gcloud account)")

	return func(ctx context.Context, c *core.Core, args []string) (result, error) {
		cfg.VMName = args[0]
		cfg.BootDiskSize = strconv.Itoa(*size)
		if *size < 10 {
			return result{}, &core.InvalidConfigError{Field: "boot disk size", Reason: "use at least 10 GB"}
		}
		if err := checkPorts(cfg.PortMapping); err != nil {
			return result{}, err
		}
		// A zone is its region and a letter.
		i := strings.LastIndex(cfg.Zone, "-")
		if i <= 0 {
			return result{}, &core.InvalidConfigError{Field: "zone", Reason: fmt.Sprintf("%q is not a zone; an example is %s", cfg.Zone, defaultZone)}
		}
		cfg.Region = cfg.Zone[:i]

		resume, err := unfinished(ctx, c, cfg.VMName)
		if err != nil {
			return result{}, err
		}
		if cfg.ProjectID, err = orCurrentProject(ctx, c, cfg.ProjectID); err != nil {
			return result{}, err
		}
		if cfg.Username == "" || cfg.UserDomain == "" {
			user, domain := c.GCloud.Account(ctx)
			cfg.Username = cmp.Or(cfg.Username, user, platform.DetectUsername())
			cfg.UserDomain = cmp.Or(cfg.UserDomain, domain)
		}
		if cfg.ImageProject, cfg.Image, err = findImage(ctx, c.GCloud, *image); err != nil {
			return result{}, err
		}

		// ApplyVM would update a VM another vmup creates in the meantime.
		confirm, appeared := c.Confirm, false
		c.Confirm = func(q core.Question) bool {
			if appeared = q.Action == core.ActionUpdate && !resume; appeared {
				return false
			}
			return confirm(q)
		}
		res, err := c.ApplyVM(ctx, cfg)
		if appeared {
			return result{}, &existsError{cfg.VMName}
		}
		if err != nil {
			return result{}, err
		}
		tunnels, err := tunnelResults(res.Tunnels)
		return result{vmCreatedJSON{cfg.VMName, res.Status, tunnels}, func(w io.Writer) {
			fmt.Fprintf(w, "VM '%s' created (status: %s).\n", cfg.VMName, res.Status)
			fmt.Fprintf(w, "Its password is shown by: vmup vm status %s --show-password\n\n", cfg.VMName)
			writeTunnels(w, tunnels)
		}}, err
	}
}

func checkPorts(mapping string) error {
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
			return &core.InvalidConfigError{Field: "ports", Reason: fmt.Sprintf("%q is not LOCAL:REMOTE, for example 8787:8787", pair)}
		}
	}
	return nil
}

// unfinished reports whether creating the VM failed earlier, leaving only its
// configuration. If there is such a VM it returns *existsError.
func unfinished(ctx context.Context, c *core.Core, name string) (bool, error) {
	vm, err := c.VMStatus(ctx, name)
	switch {
	case errors.As(err, new(*core.NotFoundError)):
		return false, nil
	case err != nil:
		return false, err
	case vm.StatusErr != nil:
		return false, fmt.Errorf("%w, and its status could not be read: %w", &existsError{name}, vm.StatusErr)
	case vm.Status != "UNKNOWN":
		return false, &existsError{name}
	}
	return true, nil
}

// findImage returns the project and name of the image that want names. Without
// want it is the first one the interactive interface would offer from the
// configured image project.
func findImage(ctx context.Context, images core.Catalog, want string) (project, name string, err error) {
	if i := strings.LastIndex(want, "/"); i >= 0 {
		return want[:i], want[i+1:], nil
	}
	var own []core.Image
	if p := core.GetSettings().ImageProject; p != "" {
		own, err = images.Images(ctx, p)
		if err != nil && !core.IsAccessDenied(err) {
			return "", "", fmt.Errorf("list the images of project %s: %w", p, err)
		}
	}
	if want == "" {
		if len(own) == 0 {
			return "", "", &core.InvalidConfigError{Field: "image",
				Reason: "there is no default one, so pass --image, for example --image debian-12 ('gcloud compute images list' lists them)"}
		}
		return own[0].Project, own[0].Name, nil
	}
	if img, ok := matchImage(own, want); ok {
		return img.Project, img.Name, nil
	}
	standard, err := images.StandardImages(ctx)
	if err != nil {
		return "", "", err
	}
	if img, ok := matchImage(standard, want); ok {
		return img.Project, img.Name, nil
	}
	return "", "", &core.InvalidConfigError{Field: "image",
		Reason: fmt.Sprintf("no image or family is named %q; 'gcloud compute images list' lists them", want)}
}

// matchImage finds an image by name or, failing that, the newest of a family.
// Names within a family end in a date or version.
func matchImage(images []core.Image, want string) (best core.Image, ok bool) {
	for _, img := range images {
		if img.Name == want {
			return img, true
		}
		if img.Family == want && img.Name > best.Name {
			best = img
		}
	}
	return best, best.Name != ""
}

type vmStartedJSON struct {
	VM             string       `json:"vm"`
	AlreadyRunning bool         `json:"already_running"`
	Tunnels        []tunnelJSON `json:"tunnels"`
}

func vmStart(*app, *flag.FlagSet) runFunc {
	return func(ctx context.Context, c *core.Core, args []string) (result, error) {
		res, err := c.StartVM(ctx, args[0])
		if err != nil {
			return result{}, err
		}
		tunnels, err := tunnelResults(res.Tunnels)
		return result{vmStartedJSON{args[0], res.AlreadyRunning, tunnels}, func(w io.Writer) {
			fmt.Fprintf(w, "VM '%s' is running.\n\n", args[0])
			writeTunnels(w, tunnels)
		}}, err
	}
}

type stoppedJSON struct {
	VM      string `json:"vm"`
	Stopped bool   `json:"stopped"` // false if it was not running, or failed
	Error   string `json:"error,omitempty"`
}

type stoppedAllJSON struct {
	VMs []stoppedJSON `json:"vms"`
}

func vmStop(_ *app, fs *flag.FlagSet) runFunc {
	all := fs.Bool("all", false, "close every tunnel and stop every VM, in all projects")
	return func(ctx context.Context, c *core.Core, args []string) (result, error) {
		if *all == (len(args) == 1) {
			return result{}, &usageError{"give either the NAME of a VM or --all", "vm stop"}
		}
		if !*all {
			if err := c.StopVM(ctx, args[0]); err != nil {
				return result{}, err
			}
			return result{stoppedJSON{VM: args[0], Stopped: true}, say("VM '%s' stopped.", args[0])}, nil
		}
		rs, err := c.StopAll(ctx)
		if err != nil && rs == nil {
			return result{}, err
		}
		out, stopped, failed := []stoppedJSON{}, 0, 0
		for _, r := range rs {
			out = append(out, stoppedJSON{r.VM, r.Stopped, errText(r.Err)})
			if r.Stopped {
				stopped++
			}
			if r.Err != nil {
				failed++
			}
		}
		if err == nil && failed > 0 {
			err = fmt.Errorf("%d VM(s) may still be running", failed)
		}
		return result{stoppedAllJSON{out}, say("%d VM(s) stopped.", stopped)}, err
	}
}

type destroyedJSON struct {
	VM        string `json:"vm"`
	Destroyed bool   `json:"destroyed"`
}

func vmDestroy(*app, *flag.FlagSet) runFunc {
	return func(ctx context.Context, c *core.Core, args []string) (result, error) {
		if err := c.DestroyVM(ctx, args[0]); err != nil {
			return result{}, err
		}
		return result{destroyedJSON{args[0], true}, say("VM '%s' destroyed.", args[0])}, nil
	}
}
