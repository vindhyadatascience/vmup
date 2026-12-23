package core

import (
	"context"
	"errors"
	"os/exec"
	"slices"
	"strings"

	"github.com/vindhyadatascience/vmup/internal/config"
	"github.com/vindhyadatascience/vmup/internal/terminal"
)

// AutomaticTerminal is the setting that leaves the choice of a terminal to
// vmup. The empty string means the same.
const AutomaticTerminal = "automatic"

// launcher is replaced in tests.
var launcher interface {
	Installed() []terminal.Terminal
	Open(ctx context.Context, id string, cmd *exec.Cmd) (terminal.Terminal, error)
} = terminal.New()

// Terminals lists the installed terminal programs, the preferred one first and
// after it the one that is chosen automatically.
func Terminals() []terminal.Terminal {
	all := launcher.Installed()
	if i := indexTerminal(all, GetSettings().Terminal); i > 0 {
		preferred := all[i]
		all = slices.Insert(slices.Delete(all, i, i+1), 0, preferred)
	}
	return all
}

// DefaultTerminal returns the terminal that is chosen automatically, or a zero
// one if none is installed.
func DefaultTerminal() terminal.Terminal {
	if all := launcher.Installed(); len(all) > 0 {
		return all[0]
	}
	return terminal.Terminal{}
}

func indexTerminal(all []terminal.Terminal, id string) int {
	return slices.IndexFunc(all, func(t terminal.Terminal) bool { return t.ID == id })
}

// OpenTerminal runs cmd in a new window of the terminal with the given ID, and
// returns which it was. An empty ID means the preferred one, or the automatic
// choice if that is no longer installed.
func OpenTerminal(ctx context.Context, id string, cmd *exec.Cmd) (terminal.Terminal, error) {
	if id == "" {
		if preferred := GetSettings().Terminal; indexTerminal(launcher.Installed(), preferred) >= 0 {
			id = preferred
		}
	}
	t, err := launcher.Open(ctx, id, cmd)
	var missing *terminal.NotInstalledError
	if id != "" && errors.As(err, &missing) {
		return t, &InvalidConfigError{Field: "terminal", Reason: missing.Error()}
	}
	return t, err
}

// SetTerminal sets Settings.Terminal to the ID of an installed terminal, or to
// AutomaticTerminal.
func SetTerminal(id string) error {
	id = strings.ToLower(strings.TrimSpace(id))
	if id == AutomaticTerminal {
		id = ""
	}
	if all := launcher.Installed(); id != "" && indexTerminal(all, id) < 0 {
		return &InvalidConfigError{Field: "terminal", Reason: (&terminal.NotInstalledError{ID: id, Installed: all}).Error()}
	}
	s := config.LoadSettings()
	s.Terminal = id
	return config.SaveSettings(s)
}
