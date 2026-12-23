package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"syscall"

	"github.com/vindhyadatascience/vmup/internal/core"
)

// Main runs the command line args, without the program's name, and returns the
// exit code.
func Main(args []string) int {
	// The first interrupt stops the command in an orderly way, the second at
	// once, and a third is left to end the process.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	kill, killNow := context.WithCancel(context.Background())
	defer killNow()
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-signals
		cancel()
		<-signals
		signal.Stop(signals)
		killNow()
	}()

	a := &app{
		newCore: func() *core.Core {
			c := core.New("cli")
			c.Terraform = patientTerraform{c.Terraform, kill, os.Stderr}
			return c
		},
		in: os.Stdin, out: os.Stdout, err: os.Stderr,
		runSession: (*exec.Cmd).Run, openTerminal: core.OpenTerminal,
		interactive: isTerminal(os.Stdin) && isTerminal(os.Stderr),
	}
	return a.run(ctx, args)
}

func isTerminal(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

// patientTerraform lets a terraform step that changes something finish when
// the command is interrupted, until kill is cancelled. Cancelling its context
// kills terraform outright, before it can save what it has created. On a
// terminal terraform may get the interrupt as well, and then stops by itself.
type patientTerraform struct {
	core.Terraform
	kill context.Context
	err  io.Writer
}

func (t patientTerraform) Open(dir, execPath string, out io.Writer) (core.Workspace, error) {
	ws, err := t.Terraform.Open(dir, execPath, out)
	if err != nil {
		return nil, err
	}
	return patientWorkspace{ws, t}, nil
}

type patientWorkspace struct {
	core.Workspace
	t patientTerraform
}

func (w patientWorkspace) Apply(ctx context.Context) error {
	return w.finish(ctx, w.Workspace.Apply)
}

func (w patientWorkspace) Destroy(ctx context.Context) error {
	return w.finish(ctx, w.Workspace.Destroy)
}

func (w patientWorkspace) Import(ctx context.Context, address, id string) error {
	return w.finish(ctx, func(ctx context.Context) error { return w.Workspace.Import(ctx, address, id) })
}

func (w patientWorkspace) finish(ctx context.Context, step func(context.Context) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() {
		fmt.Fprintln(w.t.err, "Interrupted. Waiting for terraform to finish this step; interrupting again kills it, and vmup may then lose track of what it created.")
	})
	defer stop()
	err := step(w.t.kill)
	if ctx.Err() != nil && err != nil {
		return fmt.Errorf("%w: %w", ctx.Err(), err)
	}
	if err != nil {
		return err
	}
	return ctx.Err()
}
