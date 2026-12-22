package gcloud

import (
	"io"
	"os/exec"
)

func runOnTerminal(*exec.Cmd, io.Writer) (ran bool, err error) { return false, nil }
