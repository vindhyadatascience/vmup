//go:build !windows

package desktop

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// shellCommand returns the user's shell as a login shell, since an app does not
// have the environment that one sets up.
func shellCommand() *exec.Cmd {
	for _, shell := range []string{os.Getenv("SHELL"), "/bin/zsh", "/bin/bash"} {
		if shell == "" {
			continue
		}
		if path, err := exec.LookPath(shell); err == nil {
			return loginShell(path)
		}
	}
	return loginShell("/bin/sh")
}

func loginShell(path string) *exec.Cmd {
	cmd := exec.Command(path)
	cmd.Args[0] = "-" + filepath.Base(path)
	return cmd
}

// terminalEnv is what programs need to know about the terminal in the app.
func terminalEnv() []string {
	env := []string{"TERM=xterm-256color", "COLORTERM=truecolor", "TERM_PROGRAM=vmup", "TERM_PROGRAM_VERSION="}
	if os.Getenv("LC_ALL") == "" && os.Getenv("LC_CTYPE") == "" && os.Getenv("LANG") == "" {
		// As when started from the Dock. Without it only ASCII works.
		if runtime.GOOS == "darwin" {
			return append(env, "LANG=en_US.UTF-8")
		}
		return append(env, "LANG=C.UTF-8")
	}
	return env
}
