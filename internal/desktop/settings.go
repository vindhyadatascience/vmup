package desktop

import (
	"context"
	"reflect"
	"strings"

	"github.com/vindhyadatascience/vmup/internal/config"
	"github.com/vindhyadatascience/vmup/internal/core"
	"github.com/vindhyadatascience/vmup/internal/terminal"
)

// Settings are the user's settings.
type Settings struct {
	DataDir        string `json:"dataDir"` // where the VMs' and disks' configuration and state are kept
	DefaultDataDir string `json:"defaultDataDir"`
	ImageProject   string `json:"imageProject"` // whose images are offered first; may be empty

	Terminal string `json:"terminal"` // the ID of the preferred terminal, or empty for the automatic choice
	// Terminals are the installed ones, in the order to offer them.
	Terminals []terminal.Terminal `json:"terminals"`
	// AutomaticTerminal is the name of the automatic choice.
	AutomaticTerminal string `json:"automaticTerminal"`

	Theme string `json:"theme"` // "light", "dark", or empty for the same as the computer
}

func readSettings() Settings {
	s := core.GetSettings()
	return Settings{DataDir: s.DataDir, DefaultDataDir: config.BaseDir(), ImageProject: s.ImageProject,
		Terminal: s.Terminal, Terminals: core.Terminals(), AutomaticTerminal: core.DefaultTerminal().Name,
		Theme: s.Theme}
}

// SetImageProject changes Settings.ImageProject.
func (a *App) SetImageProject(project string) error {
	if err := core.SetImageProject(project); err != nil {
		return err
	}
	a.change(func() { a.state.Settings = readSettings() })
	return nil
}

// SetTerminal changes Settings.Terminal.
func (a *App) SetTerminal(id string) error {
	if err := core.SetTerminal(id); err != nil {
		return err
	}
	a.change(func() { a.state.Settings = readSettings() })
	return nil
}

// SetTheme changes Settings.Theme. "system" means the same as the computer.
func (a *App) SetTheme(theme string) error {
	if err := core.SetTheme(theme); err != nil {
		return err
	}
	a.change(func() { a.state.Settings = readSettings() })
	return nil
}

// DataDirContents lists what a data directory holds.
type DataDirContents struct {
	Dir   string     `json:"dir"`
	VMs   []DataItem `json:"vms"`
	Disks []DataItem `json:"disks"`
}

// DataItem is a VM or disk in a data directory.
type DataItem struct {
	Name   string `json:"name"`
	Detail string `json:"detail"`
}

// DataDirPlan says what changing the data directory would mean.
type DataDirPlan struct {
	From DataDirContents `json:"from"`
	To   DataDirContents `json:"to"`
	// CannotMove is why what From holds cannot be moved to To, or empty.
	CannotMove string `json:"cannotMove,omitempty"`
}

// PlanDataDir reports what changing the data directory to dir would mean, or why
// it cannot be used. An empty dir means the default one.
func (a *App) PlanDataDir(dir string) (DataDirPlan, error) {
	plan, err := planDataDir(dir)
	if err == nil {
		a.mu.Lock()
		a.dirPlan = &plan
		a.mu.Unlock()
	}
	return plan, err
}

func planDataDir(dir string) (DataDirPlan, error) {
	from := config.CanonicalPath(config.DataDir())
	to := config.CanonicalPath(dir)
	if strings.TrimSpace(dir) == "" {
		to = config.CanonicalPath(config.BaseDir())
	}
	if err := config.CheckDataDir(from, to); err != nil {
		return DataDirPlan{}, err
	}
	plan := DataDirPlan{From: contentsOf(from), To: contentsOf(to)}
	if err := config.ValidateDataDir(from, to); err != nil {
		plan.CannotMove = err.Error()
	}
	return plan, nil
}

func contentsOf(dir string) DataDirContents {
	out := DataDirContents{Dir: dir, VMs: []DataItem{}, Disks: []DataItem{}}
	for _, p := range config.LoadProjectSummaries(dir) {
		out.VMs = append(out.VMs, DataItem{Name: p.Name, Detail: p.MachineType + ", " + p.Zone})
	}
	for _, d := range config.LoadDiskSummaries(dir) {
		out.Disks = append(out.Disks, DataItem{Name: d.Name, Detail: d.SizeGB + " GB, " + d.Zone})
	}
	return out
}

// SetDataDir changes the data directory to dir, with move taking the VMs and
// disks along. If there are any it asks first, unless PlanDataDir last said what
// this means and that still holds: then the user has seen it.
func (a *App) SetDataDir(dir string, move bool) (int, error) {
	title := "Switch data directory"
	if move {
		title = "Move data directory"
	}
	a.mu.Lock()
	seen := a.dirPlan
	a.mu.Unlock()
	return a.start(target{all: true}, title, func(ctx context.Context, c *core.Core, _ *operation) error {
		if plan, err := planDataDir(dir); err == nil && seen != nil && reflect.DeepEqual(plan, *seen) {
			c.Confirm = func(core.Question) bool { return true }
		}
		return c.SetDataDir(ctx, dir, move)
	})
}
