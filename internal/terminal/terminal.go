// Package terminal opens a command in a window of one of the terminal programs
// installed on this computer.
//
// Commands are lists of arguments. Where a terminal takes a command line
// instead, every argument is quoted.
package terminal

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

// Terminal is a terminal program.
type Terminal struct {
	ID   string `json:"id"` // what settings and the command line call it
	Name string `json:"name"`
}

// NotInstalledError means there is no such terminal here.
type NotInstalledError struct {
	ID        string // empty if there is none at all
	Installed []Terminal
}

func (e *NotInstalledError) Error() string {
	if len(e.Installed) == 0 {
		return "no terminal program was found that vmup can open"
	}
	ids := make([]string, len(e.Installed))
	for i, t := range e.Installed {
		ids[i] = t.ID
	}
	return fmt.Sprintf("no terminal %q was found; installed are %s", e.ID, strings.Join(ids, ", "))
}

// Launcher finds and starts terminals. Its fields are replaced in tests.
type Launcher struct {
	goos   string
	home   string
	tmp    string // where script files go
	getenv func(string) string
	look   func(name string) (string, error)
	exists func(path string) bool
	// run runs a program to its end, start one that may last as long as its
	// window.
	run   func(ctx context.Context, name string, args ...string) error
	start func(name string, args ...string) error
}

// New returns a Launcher for this computer.
func New() *Launcher {
	home, _ := os.UserHomeDir()
	return &Launcher{
		goos:   runtime.GOOS,
		home:   home,
		tmp:    os.TempDir(),
		getenv: os.Getenv,
		look:   exec.LookPath,
		exists: func(path string) bool { _, err := os.Stat(path); return err == nil },
		run:    run,
		start:  start,
	}
}

// program is a terminal vmup knows how to use.
type program struct {
	Terminal
	bin    string   // its command, if it is started by that
	places []string // where it may be if bin is not in PATH, or the macOS app
	// open opens a window running cmd; path is where the terminal was found.
	open func(l *Launcher, ctx context.Context, path string, cmd *exec.Cmd) error
}

// programs lists the terminals for this system. The first that is installed is
// the automatic choice: Ghostty, then what the system comes with.
func (l *Launcher) programs() []program {
	switch l.goos {
	case "darwin":
		return l.macPrograms()
	case "windows":
		return l.windowsPrograms()
	}
	return linuxPrograms
}

// find returns where p is installed, or "".
func (l *Launcher) find(p program) string {
	if p.bin != "" {
		if path, err := l.look(p.bin); err == nil {
			return path
		}
	}
	for _, path := range p.places {
		if l.exists(path) {
			return path
		}
	}
	return ""
}

// Installed lists the terminals there are, the automatic choice first.
func (l *Launcher) Installed() []Terminal {
	found := []Terminal{}
	for _, p := range l.programs() {
		if l.find(p) != "" {
			found = append(found, p.Terminal)
		}
	}
	return found
}

// Open runs cmd in a new window of the terminal with the given ID, or of the
// automatic choice if it is empty. It does not wait for cmd to end. If cmd
// fails the window stays open to show why.
func (l *Launcher) Open(ctx context.Context, id string, cmd *exec.Cmd) (Terminal, error) {
	if cmd.Err != nil {
		return Terminal{}, cmd.Err
	}
	for _, p := range l.programs() {
		if id != "" && p.ID != id {
			continue
		}
		if path := l.find(p); path != "" {
			if err := p.open(l, ctx, path, cmd); err != nil {
				return p.Terminal, fmt.Errorf("could not open %s: %w", p.Name, err)
			}
			return p.Terminal, nil
		}
	}
	return Terminal{}, &NotInstalledError{id, l.Installed()}
}

// argv returns the program and arguments cmd stands for.
func argv(cmd *exec.Cmd) []string {
	if len(cmd.Args) == 0 {
		return []string{cmd.Path}
	}
	return append([]string{cmd.Path}, cmd.Args[1:]...)
}

// passedOn are the variables a command gets from vmup's environment. Many
// terminals are already running, or are started by the system, and have an
// environment of their own, which may lead to another gcloud. Variables that
// can hold a secret are not among them: others can see a command's arguments.
var passedOn = []string{"PATH", "CLOUDSDK_CONFIG", "CLOUDSDK_ACTIVE_CONFIG_NAME", "CLOUDSDK_PYTHON", "SSH_AUTH_SOCK"}

// script returns shell commands that run cmd and, if it fails, wait before the
// window closes.
func (l *Launcher) script(cmd *exec.Cmd) string {
	var b strings.Builder
	for _, name := range passedOn {
		if value := l.getenv(name); value != "" {
			fmt.Fprintf(&b, "export %s=%s; ", name, quote(value))
		}
	}
	b.WriteString(quoteAll(argv(cmd)))
	b.WriteString(`; ended=$?; if [ "$ended" -ne 0 ]; then printf '\n[Ended with status %s. Press Return to close.] ' "$ended"; read -r reply; fi`)
	return b.String()
}

// shellArgv returns a command that runs script. The user's login shell sets up
// what else gcloud may need, such as proxies.
func (l *Launcher) shellArgv(cmd *exec.Cmd) []string {
	shell := l.getenv("SHELL")
	switch filepath.Base(shell) {
	case "sh", "bash", "zsh", "dash", "ksh":
	default: // others may not understand the script
		shell = "/bin/sh"
	}
	return []string{shell, "-l", "-c", l.script(cmd)}
}

// scriptFile writes script to a file for terminals that open files, or whose
// input takes no long lines. The file deletes itself and others when it runs.
func (l *Launcher) scriptFile(cmd *exec.Cmd, others ...string) (string, error) {
	f, err := os.CreateTemp(l.tmp, "vmup-*.command")
	if err != nil {
		return "", err
	}
	remove := quoteAll(append([]string{f.Name()}, others...))
	_, err = f.WriteString("#!/bin/sh\nrm -f " + remove + "\nclear\n" + l.script(cmd) + "\n")
	if err := errors.Join(err, f.Chmod(0o700), f.Close()); err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// quote quotes s for a POSIX shell.
func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func quoteAll(args []string) string {
	quoted := make([]string, len(args))
	for i, arg := range args {
		quoted[i] = quote(arg)
	}
	return strings.Join(quoted, " ")
}

// with returns an open function for terminals that take a command as the
// arguments after some of their own.
func with(before ...string) func(*Launcher, context.Context, string, *exec.Cmd) error {
	return func(l *Launcher, _ context.Context, path string, cmd *exec.Cmd) error {
		return l.start(path, slices.Concat(before, l.shellArgv(cmd))...)
	}
}

func run(ctx context.Context, name string, args ...string) error {
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if text := strings.TrimSpace(string(out)); err != nil && text != "" {
		return fmt.Errorf("%s: %w", text, err)
	}
	return err
}

// startTime is how long a terminal gets to fail.
const startTime = 500 * time.Millisecond

func start(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Dir, _ = os.UserHomeDir()
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	select {
	case err := <-ended:
		return err
	case <-time.After(startTime):
		return nil
	}
}
