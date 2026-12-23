//go:build !windows

package terminal

import (
	"os/exec"
	"syscall"
)

// detach keeps cmd running when the terminal vmup itself is in is closed or
// interrupted.
func detach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }
