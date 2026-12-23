//go:build !windows

package desktop

import (
	"os"
	"os/exec"
	"syscall"
)

// detach gives cmd a session of its own: it cannot stop to ask on a terminal,
// and killTree reaches everything it starts.
func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

func killTree(p *os.Process) { _ = syscall.Kill(-p.Pid, syscall.SIGKILL) }
