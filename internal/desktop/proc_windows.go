package desktop

import (
	"os"
	"os/exec"
	"strconv"
)

func detach(*exec.Cmd) {}

func killTree(p *os.Process) {
	if exec.Command("taskkill", "/F", "/T", "/PID", strconv.Itoa(p.Pid)).Run() != nil {
		_ = p.Kill()
	}
}
