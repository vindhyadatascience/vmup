package core

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/vindhyadatascience/vmup/internal/config"
)

// Settings are the user's settings with defaults filled in.
type Settings struct {
	DataDir string // where the VMs' and disks' configuration and state are kept
	// ImageProject is the project whose images are offered first for a new VM,
	// or "" for the public images only.
	ImageProject string
	// Terminal is the ID of the preferred terminal program, or "" for the
	// automatic choice. It may have been uninstalled since it was set.
	Terminal string
	// Theme is how the desktop app looks: ThemeLight, ThemeDark, or "" for the
	// same as the computer.
	Theme string
	// TailscaleSecret names the Secret Manager secret new VMs join a tailnet
	// with, as projects/PROJECT/secrets/NAME, or "" for no Tailscale.
	TailscaleSecret string
}

// The themes to choose from. ThemeSystem is stored as the empty string.
const (
	ThemeSystem = "system"
	ThemeLight  = "light"
	ThemeDark   = "dark"
)

// GetSettings returns the settings in force.
func GetSettings() Settings {
	s := config.LoadSettings()
	return Settings{DataDir: config.DataDir(), ImageProject: s.EffectiveImageProject(), Terminal: s.Terminal,
		Theme: s.Theme, TailscaleSecret: s.TailscaleSecret}
}

// secretName is a secret's resource name. The parts go into the VM's startup
// script, so it allows no other characters.
var secretName = regexp.MustCompile(`^projects/[a-z0-9-]+/secrets/[A-Za-z0-9_-]+$`)

// SetTailscaleSecret sets Settings.TailscaleSecret. VMs that exist stay as they
// are.
func SetTailscaleSecret(name string) error {
	name = strings.TrimSpace(name)
	if name != "" && !secretName.MatchString(name) {
		return &InvalidConfigError{Field: "Tailscale secret", Reason: fmt.Sprintf("%q is not projects/PROJECT/secrets/NAME", name)}
	}
	s := config.LoadSettings()
	s.TailscaleSecret = name
	return config.SaveSettings(s)
}

// SetImageProject sets Settings.ImageProject.
func SetImageProject(project string) error {
	project = strings.TrimSpace(project)
	s := config.LoadSettings()
	s.ImageProject = &project
	return config.SaveSettings(s)
}

// SetTheme sets Settings.Theme.
func SetTheme(theme string) error {
	switch theme {
	case ThemeLight, ThemeDark:
	case ThemeSystem, "":
		theme = ""
	default:
		return &InvalidConfigError{Field: "theme", Reason: fmt.Sprintf("%q is not system, light or dark", theme)}
	}
	s := config.LoadSettings()
	s.Theme = theme
	return config.SaveSettings(s)
}

// SetDataDir changes the data directory; an empty dir means the default one.
// With move it takes the VMs and disks along. Without, vmup no longer sees them,
// though they keep running and costing money. If there are any, it asks Confirm
// first either way.
func (c *Core) SetDataDir(ctx context.Context, dir string, move bool) error {
	if strings.TrimSpace(dir) == "" {
		dir = config.BaseDir()
	}
	dir = config.CanonicalPath(dir)
	old := config.CanonicalPath(config.DataDir())
	if dir == old {
		return nil
	}
	if c.DataRoot != "" && !strings.HasPrefix(dir, config.CanonicalPath(c.DataRoot)+string(filepath.Separator)) {
		return &InvalidConfigError{Field: "data directory", Reason: "with these test data it has to be inside " + c.DataRoot}
	}
	check := config.CheckDataDir
	if move {
		check = config.ValidateDataDir
	}
	if err := check(old, dir); err != nil {
		return &InvalidConfigError{Field: "data directory", Reason: err.Error()}
	}

	if vms, disks := config.CountDataItems(old); vms+disks > 0 {
		q := Question{Action: ActionSwitchData, Text: fmt.Sprintf(
			"Switch to %s, leaving %d VM(s) and %d disk(s) behind in %s? vmup will not see them, and they keep costing money.", dir, vms, disks, old)}
		if move {
			q.Action, q.Text = ActionMoveData, fmt.Sprintf("Move %d VM(s) and %d disk(s) from %s to %s?", vms, disks, old, dir)
		}
		if err := c.confirm(q); err != nil {
			return err
		}
	}
	if move {
		unlock, err := c.lockAll(string(ActionMoveData))
		if err != nil {
			return err
		}
		defer unlock()
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := config.MigrateData(old, dir); err != nil {
			return fmt.Errorf("move data directory: %w", err)
		}
	}

	s := config.LoadSettings()
	if s.DataDir = dir; dir == config.BaseDir() {
		s.DataDir = ""
	}
	if err := config.SaveSettings(s); err != nil {
		if move {
			return fmt.Errorf("the data is now in %s, but saving that setting failed: %w", dir, err)
		}
		return err
	}
	return nil
}

// lockAll takes the lock of every VM and disk, or none and returns *BusyError.
func (c *Core) lockAll(action string) (func(), error) {
	var unlocks []func()
	unlock := func() {
		for _, f := range unlocks {
			f()
		}
	}
	take := func(names []string, lock func(name, action string) (func(), error)) error {
		for _, name := range names {
			f, err := lock(name, action)
			if err != nil {
				return err
			}
			unlocks = append(unlocks, f)
		}
		return nil
	}
	err := take(config.ListProjects(), c.lockVM)
	if err == nil {
		err = take(config.ListDisks(), c.lockDisk)
	}
	if err != nil {
		unlock()
		return nil, err
	}
	return unlock, nil
}
