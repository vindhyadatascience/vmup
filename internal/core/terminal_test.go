package core

import (
	"context"
	"os/exec"
	"slices"
	"testing"

	"github.com/vindhyadatascience/vmup/internal/terminal"
)

type fakeLauncher struct {
	installed []string
	opened    string
}

func (l *fakeLauncher) Installed() []terminal.Terminal {
	out := []terminal.Terminal{}
	for _, id := range l.installed {
		out = append(out, terminal.Terminal{ID: id})
	}
	return out
}

func (l *fakeLauncher) Open(_ context.Context, id string, _ *exec.Cmd) (terminal.Terminal, error) {
	if id != "" && !slices.Contains(l.installed, id) {
		return terminal.Terminal{}, &terminal.NotInstalledError{ID: id, Installed: l.Installed()}
	}
	l.opened = id
	return terminal.Terminal{ID: id}, nil
}

func TestTerminals(t *testing.T) {
	settingsSetup(t)
	l := &fakeLauncher{installed: []string{"ghostty", "terminal", "kitty"}}
	old := launcher
	launcher = l
	t.Cleanup(func() { launcher = old })
	order := func() (ids []string) {
		for _, term := range Terminals() {
			ids = append(ids, term.ID)
		}
		return ids
	}
	open := func(id string) string {
		t.Helper()
		_, err := OpenTerminal(bg, id, nil)
		noErr(t, err)
		return l.opened
	}

	wantEqual(t, "automatic order", order(), []string{"ghostty", "terminal", "kitty"})
	wantEqual(t, "automatic", open(""), "")

	noErr(t, SetTerminal(" Kitty "))
	wantEqual(t, "setting", GetSettings().Terminal, "kitty")
	wantEqual(t, "preferred order", order(), []string{"kitty", "ghostty", "terminal"})
	wantEqual(t, "automatic choice", DefaultTerminal().ID, "ghostty")
	wantEqual(t, "preferred", open(""), "kitty")
	wantEqual(t, "another", open("terminal"), "terminal")
	_, err := OpenTerminal(bg, "nope", nil)
	wantAs[*InvalidConfigError](t, err)
	wantAs[*InvalidConfigError](t, SetTerminal("nope"))

	l.installed = l.installed[:2]
	wantEqual(t, "preferred is gone", open(""), "")

	noErr(t, SetTerminal(AutomaticTerminal))
	wantEqual(t, "automatic again", GetSettings().Terminal, "")
}

func TestTunnelSSHCommand(t *testing.T) {
	settingsSetup(t)
	cfg := testConfig("a")
	cfg.Username = "ann"
	addVM(t, cfg)
	cmd, err := TunnelSSHCommand("a", "2222")
	noErr(t, err)
	args := cmd.Args
	wantEqual(t, "command", []string{args[0], args[1], args[2], args[3], args[5], args[6], args[7]},
		[]string{"ssh", "-p", "2222", "-i", "-o", "HostKeyAlias=a", "ann@localhost"})
	_, err = TunnelSSHCommand("b", "2222")
	wantAs[*NotFoundError](t, err)
}
