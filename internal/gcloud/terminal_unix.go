//go:build !windows

package gcloud

import (
	"io"
	"os/exec"
	"syscall"
	"time"

	"github.com/creack/pty"
)

// runOnTerminal runs cmd with its output on a new terminal, copied to out. ran
// is false if there is no terminal to be had; cmd is then untouched.
func runOnTerminal(cmd *exec.Cmd, out io.Writer) (ran bool, err error) {
	ptmx, tty, err := pty.Open()
	if err != nil {
		return false, nil
	}
	defer ptmx.Close()
	_ = pty.Setsize(ptmx, &pty.Winsize{Rows: 24, Cols: 100})

	cmd.Stdout, cmd.Stderr = tty, tty
	// scp draws only in the terminal's foreground, where the leader of a new
	// session with this as its controlling terminal is.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 1}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	err = cmd.Start()
	tty.Close()
	if err != nil {
		return true, err
	}
	copied := make(chan struct{})
	go func() {
		defer close(copied)
		_, _ = io.Copy(out, ptmx) // ends with an error on some systems
	}()
	err = cmd.Wait()
	select {
	case <-copied:
	case <-time.After(2 * time.Second): // something it started lives on
		ptmx.Close()
		<-copied
	}
	return true, err
}
