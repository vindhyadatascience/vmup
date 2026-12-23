package cli

import (
	"context"
	"flag"
	"fmt"
	"io"

	"github.com/vindhyadatascience/vmup/internal/core"
)

var overviewCommands = []command{
	{name: "status", short: "Show all VMs, tunnels and data disks", setup: status},
	{name: "doctor", offline: true, short: "Check that everything vmup needs is in place",
		long: "It fails if something is missing that vmup cannot install by itself.", setup: doctor},
}

var tunnelCommands = []command{
	{name: "tunnel list", args: "[VM]", max: 1, offline: true, short: "List open tunnels", setup: tunnelList},
	{name: "tunnel start", args: "VM", min: 1, max: 1, short: "Open the tunnels of a running VM",
		long: "They stay open after the command ends.", setup: tunnelStart},
	{name: "tunnel stop", args: "VM", min: 1, max: 1, offline: true, short: "Close all tunnels of a VM", setup: tunnelStop},
}

var transferCommands = []command{
	{name: "transfer up", args: "VM LOCAL REMOTE", min: 3, max: 3, short: "Copy a file or directory to a VM",
		long: "Files already there are overwritten. REMOTE is relative to the home directory.", setup: transfer(core.Upload)},
	{name: "transfer down", args: "VM REMOTE LOCAL", min: 3, max: 3, short: "Copy a file or directory from a VM",
		long: `Files already there are overwritten. REMOTE is relative to the home directory.
Copying a directory needs --recurse.`, setup: transfer(core.Download)},
}

var settingsCommands = []command{
	{name: "settings get", args: "[KEY]", max: 1, offline: true, short: "Show all settings, or the value of one",
		long: settingsHelp, setup: settingsGet},
	{name: "settings set", args: "KEY VALUE", min: 2, max: 2, offline: true, asks: true, short: "Change a setting",
		long: settingsHelp + `

Changing data-dir asks for confirmation if vmup manages any VMs or disks.
Unless --move is given they are left behind: vmup no longer sees them, but they
keep running and costing money.`, setup: settingsSet},
}

const settingsHelp = `Settings:
  data-dir       where the state of VMs and disks is kept; empty for ~/.vmup
  image-project  project whose images come first for a new VM; empty for none
  terminal       program that opens windows for SSH: one that is installed, such as
                 ghostty, or "automatic" for Ghostty or else the system's own
  tailscale-secret
                 Secret Manager secret new VMs join your tailnet with, as
                 projects/PROJECT/secrets/NAME; empty for no Tailscale`

type statusJSON struct {
	VMs   []vmJSON   `json:"vms"`
	Disks []diskJSON `json:"disks"`
}

func status(a *app, _ *flag.FlagSet) runFunc {
	return func(ctx context.Context, c *core.Core, _ []string) (result, error) {
		vms, err := a.listVMs(ctx, c)
		if err != nil {
			return result{}, err
		}
		disks, err := a.listDisks(ctx, c)
		if err != nil {
			return result{}, err
		}
		return result{statusJSON{vms, disks}, func(w io.Writer) {
			writeVMs(w, vms)
			fmt.Fprintln(w)
			writeDisks(w, disks)
		}}, nil
	}
}

type doctorJSON struct {
	OK                 bool   `json:"ok"`
	GCloudInstalled    bool   `json:"gcloud_installed"`
	LoggedIn           bool   `json:"logged_in"`
	DefaultCredentials bool   `json:"application_default_credentials"`
	TerraformPath      string `json:"terraform_path"` // empty until vmup installs it
}

func doctor(*app, *flag.FlagSet) runFunc {
	return func(ctx context.Context, c *core.Core, _ []string) (result, error) {
		r, err := c.Preflight(ctx)
		if err != nil {
			return result{}, err
		}
		err = r.Err()
		check := func(ok bool) string {
			if ok {
				return "ok"
			}
			return "missing"
		}
		terraform := r.TerraformPath
		if terraform == "" {
			terraform = "not installed yet; vmup does that when it is first needed"
		}
		return result{doctorJSON{err == nil, r.GCloudInstalled, r.LoggedIn, r.ADC, r.TerraformPath}, func(w io.Writer) {
			table(w, []string{"gcloud CLI:", check(r.GCloudInstalled)},
				[]string{"gcloud login:", check(r.LoggedIn)},
				[]string{"application default credentials:", check(r.ADC)},
				[]string{"terraform:", terraform})
		}}, err
	}
}

type tunnelsJSON struct {
	Tunnels []tunnelJSON `json:"tunnels"`
}

func tunnelList(*app, *flag.FlagSet) runFunc {
	return func(ctx context.Context, c *core.Core, args []string) (result, error) {
		if len(args) == 1 {
			if _, err := core.LoadVM(args[0]); err != nil {
				return result{}, err
			}
		}
		all, err := c.ListTunnels(ctx)
		if err != nil {
			return result{}, err
		}
		if len(args) == 1 {
			all = c.VMTunnels(args[0])
		}
		out := toTunnels(all)
		return result{tunnelsJSON{out}, func(w io.Writer) { writeTunnels(w, out) }}, nil
	}
}

func tunnelStart(*app, *flag.FlagSet) runFunc {
	return func(ctx context.Context, c *core.Core, args []string) (result, error) {
		rs, err := c.StartTunnels(ctx, args[0])
		if err != nil {
			return result{}, err
		}
		out, err := tunnelResults(rs)
		return result{tunnelsJSON{out}, func(w io.Writer) { writeTunnels(w, out) }}, err
	}
}

type tunnelsStoppedJSON struct {
	VM      string `json:"vm"`
	Stopped bool   `json:"stopped"`
}

func tunnelStop(*app, *flag.FlagSet) runFunc {
	return func(ctx context.Context, c *core.Core, args []string) (result, error) {
		if err := c.StopTunnels(ctx, args[0]); err != nil {
			return result{}, err
		}
		return result{tunnelsStoppedJSON{args[0], true}, say("Tunnels of '%s' closed.", args[0])}, nil
	}
}

type transferJSON struct {
	VM        string `json:"vm"`
	Direction string `json:"direction"` // "upload" or "download"
	Local     string `json:"local"`
	Remote    string `json:"remote"`
}

func transfer(dir core.Direction) func(*app, *flag.FlagSet) runFunc {
	return func(_ *app, fs *flag.FlagSet) runFunc {
		spec := core.TransferSpec{Direction: dir}
		fs.BoolVar(&spec.Recurse, "recurse", false, "copy directories; uploading one implies it")
		short(fs, "r", "recurse")
		fs.BoolVar(&spec.Compress, "compress", false, "compress the data on the way")
		return func(ctx context.Context, c *core.Core, args []string) (result, error) {
			spec.Local, spec.Remote = args[1], args[2]
			if dir == core.Download {
				spec.Remote, spec.Local = args[1], args[2]
			}
			if err := c.Transfer(ctx, args[0], spec); err != nil {
				return result{}, err
			}
			return result{transferJSON{args[0], dir.String(), spec.Local, spec.Remote}, say("Copied.")}, nil
		}
	}
}

type settingsJSON struct {
	DataDir      *string `json:"data_dir,omitempty"`
	ImageProject *string `json:"image_project,omitempty"`
	Terminal     *string `json:"terminal,omitempty"`

	TailscaleSecret *string `json:"tailscale_secret,omitempty"`
}

const (
	keyDataDir      = "data-dir"
	keyImageProject = "image-project"
	keyTerminal     = "terminal"

	keyTailscaleSecret = "tailscale-secret"
)

// readSettings returns one setting, or all of them if key is empty.
func readSettings(key string) (result, error) {
	s := core.GetSettings()
	if s.Terminal == "" {
		s.Terminal = core.AutomaticTerminal
	}
	switch key {
	case "":
		return result{settingsJSON{&s.DataDir, &s.ImageProject, &s.Terminal, &s.TailscaleSecret}, func(w io.Writer) {
			table(w, []string{keyDataDir, s.DataDir}, []string{keyImageProject, s.ImageProject}, []string{keyTerminal, s.Terminal},
				[]string{keyTailscaleSecret, s.TailscaleSecret})
		}}, nil
	case keyDataDir:
		return result{settingsJSON{DataDir: &s.DataDir}, say("%s", s.DataDir)}, nil
	case keyImageProject:
		return result{settingsJSON{ImageProject: &s.ImageProject}, say("%s", s.ImageProject)}, nil
	case keyTerminal:
		return result{settingsJSON{Terminal: &s.Terminal}, say("%s", s.Terminal)}, nil
	case keyTailscaleSecret:
		return result{settingsJSON{TailscaleSecret: &s.TailscaleSecret}, say("%s", s.TailscaleSecret)}, nil
	}
	return result{}, &usageError{fmt.Sprintf("unknown setting %q", key), "settings get"}
}

func settingsGet(*app, *flag.FlagSet) runFunc {
	return func(_ context.Context, _ *core.Core, args []string) (result, error) {
		if len(args) == 0 {
			return readSettings("")
		}
		return readSettings(args[0])
	}
}

func settingsSet(_ *app, fs *flag.FlagSet) runFunc {
	move := fs.Bool("move", false, "with data-dir: move the VMs' and disks' state to the new directory")
	return func(ctx context.Context, c *core.Core, args []string) (result, error) {
		if *move && args[0] != keyDataDir {
			return result{}, &usageError{"--move is only for data-dir", "settings set"}
		}
		var err error
		switch args[0] {
		case keyDataDir:
			err = c.SetDataDir(ctx, args[1], *move)
		case keyImageProject:
			err = core.SetImageProject(args[1])
		case keyTerminal:
			err = core.SetTerminal(args[1])
		case keyTailscaleSecret:
			err = core.SetTailscaleSecret(args[1])
		default:
			err = &usageError{fmt.Sprintf("unknown setting %q", args[0]), "settings set"}
		}
		if err != nil {
			return result{}, err
		}
		return readSettings(args[0])
	}
}
