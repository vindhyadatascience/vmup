package fakecloud

import (
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/vindhyadatascience/vmup/internal/core"
	"github.com/vindhyadatascience/vmup/internal/desktop"
)

// Hooks keeps what a desktop.App does outside of core from reaching anything
// real, apart from its shells on this computer: those are real, but begin in the
// home directory given to New, with a prompt that names neither the user nor the
// computer. Call it after New.
func Hooks(hooks *desktop.Hooks, cloud *Cloud) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	// Without a .zshrc zsh asks new users to set it up. sh and bash read .profile.
	if err := os.Unsetenv("ZDOTDIR"); err != nil {
		return err
	}
	for _, name := range []string{".zshrc", ".profile"} {
		if err := os.WriteFile(filepath.Join(os.Getenv("HOME"), name), []byte("PS1='demo$ '\n"), 0o600); err != nil {
			return err
		}
	}
	hooks.OpenURL = func(url string) error {
		log.Print("would open in the browser: ", url)
		return nil
	}
	hooks.OpenTerminal = func(id string, cmd *exec.Cmd) error {
		if id == "" {
			id = "the preferred terminal"
		}
		log.Printf("would run in %s: %s", id, strings.Join(cmd.Args, " "))
		return nil
	}
	hooks.SSHCommand = func(vm string) (*exec.Cmd, error) {
		if _, err := core.SSHCommand(vm); err != nil {
			return nil, err
		}
		return fakeSSH(vm), nil
	}
	hooks.LoginCommand = func(kind core.AuthKind) *exec.Cmd {
		cloud.SetLogin(kind, true)
		return exec.Command(self, "-version") // something that succeeds
	}
	return nil
}

// fakeSSH returns a shell that says it is on a VM. It is on this computer.
func fakeSSH(vm string) *exec.Cmd {
	const notice = "Pretending to be connected: this shell runs on your own computer."
	if runtime.GOOS == "windows" {
		return exec.Command("cmd.exe", "/k", "prompt "+vm+"$G$S & echo "+notice)
	}
	cmd := exec.Command("/bin/sh", "-c", `echo "$1"; PS1="you@$2:~\$ " ENV= exec /bin/sh -i`, "sh", notice, vm)
	cmd.Dir = os.Getenv("HOME") // the temporary one
	return cmd
}
