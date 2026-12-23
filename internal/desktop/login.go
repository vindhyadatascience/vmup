package desktop

import (
	"context"
	"fmt"
	"time"

	"github.com/vindhyadatascience/vmup/internal/core"
)

// Login logs the user in to Google Cloud. gcloud opens the browser for it and
// waits until the user is done there.
func (a *App) Login(kind core.AuthKind) (int, error) {
	title := "Log in to Google Cloud"
	switch kind {
	case core.AuthLogin:
	case core.AuthADC:
		title = "Set up application credentials"
	default:
		return 0, fmt.Errorf("unknown login %q", kind)
	}
	if err := a.core.CheckGCloud(); err != nil {
		return 0, err
	}
	return a.start(target{login: true}, title, func(ctx context.Context, _ *core.Core, o *operation) error {
		a.change(func() { o.Login = kind })
		a.log(o, LevelStep, "Continue in your browser...", false)
		out := core.NewLineWriter(func(line string, replace bool) {
			if line != "" {
				a.log(o, LevelOutput, line, replace)
			}
		})
		defer out.Flush()

		cmd := a.loginCommand(kind)
		cmd.Stdout, cmd.Stderr = out, out
		// gcloud is a wrapper script on some systems: end what it started too.
		detach(cmd)
		cmd.WaitDelay = 2 * time.Second
		if err := cmd.Start(); err != nil {
			return fmt.Errorf("run gcloud: %w", err)
		}
		stop := context.AfterFunc(ctx, func() { killTree(cmd.Process) })
		defer stop()
		if err := cmd.Wait(); err != nil {
			return fmt.Errorf("gcloud login did not finish: %w", err)
		}
		return nil
	})
}
