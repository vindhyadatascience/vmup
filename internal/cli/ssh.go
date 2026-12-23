package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os/exec"

	"github.com/vindhyadatascience/vmup/internal/core"
)

// preferredTerminal is what --in calls the terminal from the settings.
const preferredTerminal = "preferred"

var sshCommands = []command{
	{name: "ssh", args: "VM", min: 1, max: 1, short: "Open a shell on a running VM",
		long: `It runs in this terminal, or with --in in a new window of another one. Without
--in the exit code is that of the shell, or 255 if the connection failed.`, setup: ssh},
}

// sessionError means an interactive session in this terminal ended with a
// status other than 0. It has already shown why, so vmup adds nothing.
type sessionError struct{ code int }

func (e *sessionError) Error() string { return fmt.Sprintf("the session ended with status %d", e.code) }

type sshJSON struct {
	VM       string `json:"vm"`
	Terminal string `json:"terminal"`
}

func ssh(a *app, fs *flag.FlagSet) runFunc {
	in := fs.String("in", "", "open a new window of this `terminal`, such as ghostty, or of the \"preferred\" one from the settings")
	return func(ctx context.Context, _ *core.Core, args []string) (result, error) {
		cmd, err := core.SSHCommand(args[0])
		if err != nil {
			return result{}, err
		}
		if *in != "" {
			id := *in
			if id == preferredTerminal {
				id = ""
			}
			t, err := a.openTerminal(ctx, id, cmd)
			if err != nil {
				return result{}, err
			}
			return result{sshJSON{args[0], t.ID}, say("Opened a shell on '%s' in %s.", args[0], t.Name)}, nil
		}
		if fs.Lookup("json").Value.String() == "true" {
			return result{}, &usageError{"--json needs --in, since the shell itself uses the output", "ssh"}
		}
		cmd.Stdin, cmd.Stdout, cmd.Stderr = a.in, a.out, a.err
		err = a.runSession(cmd)
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			code := exit.ExitCode()
			if code < 0 { // killed
				code = exitError
			}
			return result{}, &sessionError{code}
		}
		return result{text: func(io.Writer) {}}, err
	}
}
