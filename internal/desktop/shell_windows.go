package desktop

import (
	"cmp"
	"os"
	"os/exec"
)

func shellCommand() *exec.Cmd {
	for _, shell := range []string{"pwsh.exe", "powershell.exe"} {
		if path, err := exec.LookPath(shell); err == nil {
			return exec.Command(path, "-NoLogo")
		}
	}
	return exec.Command(cmp.Or(os.Getenv("COMSPEC"), "cmd.exe"))
}

func terminalEnv() []string { return []string{"COLORTERM=truecolor", "TERM_PROGRAM=vmup"} }
