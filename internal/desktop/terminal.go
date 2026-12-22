package desktop

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// openTerminal runs cmd in a new terminal window.
func openTerminal(cmd *exec.Cmd) error {
	term, err := terminalCommand(runtime.GOOS, cmd, exec.LookPath)
	if err != nil {
		return err
	}
	if err := term.Start(); err != nil {
		return err
	}
	go func() { _ = term.Wait() }()
	return nil
}

func terminalCommand(goos string, cmd *exec.Cmd, look func(string) (string, error)) (*exec.Cmd, error) {
	args := append([]string{cmd.Path}, cmd.Args[1:]...)
	switch goos {
	case "darwin":
		// Terminal, or what the user has chosen instead, runs .command files.
		// This needs no permission to control another app.
		f, err := os.CreateTemp("", "vmup-*.command")
		if err != nil {
			return nil, err
		}
		_, err = f.WriteString("#!/bin/sh\nrm -f \"$0\"\nclear\nexec " + shellQuote(args) + "\n")
		if err := errors.Join(err, f.Chmod(0o700), f.Close()); err != nil {
			os.Remove(f.Name())
			return nil, err
		}
		return exec.Command("open", f.Name()), nil
	case "windows":
		// start gives it a console of its own, and /k keeps that open to show
		// why the connection failed.
		return exec.Command("cmd", append([]string{"/c", "start", "vmup", "cmd", "/k"}, cmd.Args...)...), nil
	}
	for _, term := range [][]string{
		{"x-terminal-emulator", "-e"}, {"gnome-terminal", "--"}, {"konsole", "-e"}, {"xfce4-terminal", "-x"}, {"xterm", "-e"},
	} {
		if path, err := look(term[0]); err == nil {
			return exec.Command(path, append(term[1:], args...)...), nil
		}
	}
	return nil, errors.New("no terminal program was found; run the SSH command from the VM's details in one yourself")
}

func shellQuote(args []string) string {
	quoted := make([]string, len(args))
	for i, arg := range args {
		quoted[i] = "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
	}
	return strings.Join(quoted, " ")
}
