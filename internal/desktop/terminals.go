package desktop

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strings"

	"github.com/vindhyadatascience/vmup/internal/pty"
)

// Terminal is a terminal in the app. It stays after its program has ended, until
// it is closed.
type Terminal struct {
	ID       int    `json:"id"`
	Title    string `json:"title"`
	VM       string `json:"vm,omitempty"` // empty for a shell on this computer
	Running  bool   `json:"running"`
	ExitCode int    `json:"exitCode"` // once it is not
}

// The size until the user interface has measured its own.
const (
	defaultCols = 80
	defaultRows = 24
)

// OpenVMTerminal opens a terminal in the app with a shell on a VM and returns
// its ID.
func (a *App) OpenVMTerminal(name string) (int, error) { return a.openVMTerminal(name, 0) }

func (a *App) openVMTerminal(name string, replace int) (int, error) {
	if err := a.core.CheckGCloud(); err != nil {
		return 0, err
	}
	cmd, err := a.sshCommand(name)
	if err != nil {
		return 0, err
	}
	return a.addTerminal(Terminal{Title: name, VM: name}, cmd, replace)
}

// OpenShell opens a terminal in the app with a shell on this computer and
// returns its ID.
func (a *App) OpenShell() (int, error) { return a.openShell(0) }

func (a *App) openShell(replace int) (int, error) {
	cmd := shellCommand()
	cmd.Dir, _ = os.UserHomeDir()
	return a.addTerminal(Terminal{Title: "This computer"}, cmd, replace)
}

// ReopenTerminal puts a new terminal in the place of one that has ended and
// returns its ID.
func (a *App) ReopenTerminal(id int) (int, error) {
	a.mu.Lock()
	i := a.terminal(id)
	if i < 0 || a.state.Terminals[i].Running {
		a.mu.Unlock()
		return 0, errors.New("there is no terminal that has ended")
	}
	vm := a.state.Terminals[i].VM
	a.mu.Unlock()
	if vm != "" {
		return a.openVMTerminal(vm, id)
	}
	return a.openShell(id)
}

// addTerminal runs cmd in a new terminal, which takes the place of the one with
// the ID replace, if there is one.
func (a *App) addTerminal(t Terminal, cmd *exec.Cmd, replace int) (int, error) {
	cmd.Env = append(cmd.Environ(), terminalEnv()...)

	a.mu.Lock()
	defer a.mu.Unlock()
	if a.ctx.Err() != nil {
		return 0, errors.New("vmup is quitting")
	}
	a.nextID++
	t.ID, t.Running = a.nextID, true
	old, title := a.terminal(replace), t.Title
	if old >= 0 {
		t.Title = a.state.Terminals[old].Title
	}
	for n := 2; old < 0 && slices.ContainsFunc(a.state.Terminals, func(other Terminal) bool { return other.Title == t.Title }); n++ {
		t.Title = fmt.Sprintf("%s (%d)", title, n)
	}
	if err := a.ptys.Start(t.ID, cmd, defaultCols, defaultRows); err != nil {
		return 0, fmt.Errorf("the terminal could not be opened: %w", err)
	}
	if old >= 0 {
		a.ptys.Close(replace)
		a.state.Terminals[old] = t
	} else {
		a.state.Terminals = append(a.state.Terminals, t)
	}
	a.publish()
	return t.ID, nil
}

// terminalOutput and terminalEnded are called by a.ptys.
func (a *App) terminalOutput(out pty.Output) {
	if a.ctx.Err() == nil {
		a.hooks.Emit(EventTerm, out)
	}
}

func (a *App) terminalEnded(id, code int) {
	a.change(func() {
		if i := a.terminal(id); i >= 0 {
			a.state.Terminals[i].Running, a.state.Terminals[i].ExitCode = false, code
		}
	})
}

// terminal returns the index of a terminal, or -1. The caller holds a.mu.
func (a *App) terminal(id int) int {
	return slices.IndexFunc(a.state.Terminals, func(t Terminal) bool { return t.ID == id })
}

// runningTerminals counts them. The caller holds a.mu.
func (a *App) runningTerminals() int {
	n := 0
	for _, t := range a.state.Terminals {
		if t.Running {
			n++
		}
	}
	return n
}

// CloseTerminal closes a terminal in the app and ends what is running in it. If
// that may be something of value it asks first.
func (a *App) CloseTerminal(id int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	i := a.terminal(id)
	if i < 0 || a.ctx.Err() != nil || a.closing[id] {
		return
	}
	t := a.state.Terminals[i]
	var text string
	switch {
	case !t.Running:
	case t.VM != "":
		text = "It is still connected. Programs you started in it may end."
	case a.ptys.Busy(id):
		text = "A program is still running in it and will end."
	}
	if text == "" {
		a.removeTerminal(id)
		return
	}
	a.closing[id] = true
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		yes := a.ask(a.ctx, Question{Title: "Close the terminal “" + t.Title + "”?", Text: text, Confirm: "Close"})
		a.mu.Lock()
		defer a.mu.Unlock()
		delete(a.closing, id)
		if yes {
			a.removeTerminal(id)
		}
	}()
}

// removeTerminal is called with a.mu held.
func (a *App) removeTerminal(id int) {
	a.ptys.Close(id)
	a.state.Terminals = slices.DeleteFunc(slices.Clone(a.state.Terminals), func(t Terminal) bool { return t.ID == id })
	a.publish()
}

// AttachTerminal returns the recent output of a terminal in the app. What
// follows comes as EventTerm.
func (a *App) AttachTerminal(id int) (pty.Replay, error) { return a.ptys.Attach(id) }

// DetachTerminal says that a terminal is no longer shown, but its output was up
// to offset.
func (a *App) DetachTerminal(id int, offset int64) { a.ptys.Detach(id, offset) }

// AckTerminal says that a terminal's output has been shown up to offset. If that
// falls too far behind, the program in it has to wait.
func (a *App) AckTerminal(id int, offset int64) { a.ptys.Ack(id, offset) }

// TypeInTerminal sends what the user typed to a terminal in the app.
func (a *App) TypeInTerminal(id int, text string) error { return a.ptys.Input(id, []byte(text)) }

// ResizeTerminal sets the size of a terminal in the app in characters.
func (a *App) ResizeTerminal(id, cols, rows int) error { return a.ptys.Resize(id, cols, rows) }

// OpenLink opens a link from a terminal in the browser. Programs print what they
// like, so it has to be a web page.
func (a *App) OpenLink(link string) error {
	u, err := url.Parse(link)
	if err != nil || u.Host == "" || !strings.EqualFold(u.Scheme, "https") && !strings.EqualFold(u.Scheme, "http") {
		return errors.New("this is not a link to a web page")
	}
	return a.openURL(u.String())
}
