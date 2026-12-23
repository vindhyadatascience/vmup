//go:build !windows

package pty

import (
	"os"
	"os/exec"
	"syscall"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"
)

type unixPTY struct {
	*os.File
	cmd *exec.Cmd
}

func winsize(cols, rows int) *pty.Winsize {
	return &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)}
}

// open starts cmd as the leader of a session of its own, and so of a process
// group.
func open(cmd *exec.Cmd, cols, rows int) (device, error) {
	f, err := pty.StartWithSize(cmd, winsize(cols, rows))
	if err != nil {
		return nil, err
	}
	return &unixPTY{f, cmd}, nil
}

func (p *unixPTY) resize(cols, rows int) error { return pty.Setsize(p.File, winsize(cols, rows)) }

func (p *unixPTY) wait() int {
	_ = p.cmd.Wait()
	if ws, ok := p.cmd.ProcessState.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal()) // as shells do
	}
	return p.cmd.ProcessState.ExitCode()
}

// foreground returns the process group that has the terminal, or 0.
func (p *unixPTY) foreground() int {
	pgrp := 0
	if conn, err := p.SyscallConn(); err == nil {
		_ = conn.Control(func(fd uintptr) {
			if n, err := unix.IoctlGetInt(int(fd), unix.TIOCGPGRP); err == nil {
				pgrp = n
			}
		})
	}
	return pgrp
}

func (p *unixPTY) busy() bool {
	pgrp := p.foreground()
	return pgrp > 0 && pgrp != p.cmd.Process.Pid
}

func (p *unixPTY) signal(sig syscall.Signal) {
	if p.busy() {
		_ = syscall.Kill(-p.foreground(), sig)
	}
	_ = syscall.Kill(-p.cmd.Process.Pid, sig)
}

func (p *unixPTY) hangup() {
	p.signal(syscall.SIGHUP)
	p.signal(syscall.SIGCONT) // or a stopped one would not notice
}

func (p *unixPTY) kill() { p.signal(syscall.SIGKILL) }
