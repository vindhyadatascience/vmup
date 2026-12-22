package gcloud

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"

	"github.com/vindhyadatascience/vmup/internal/config"
)

func IsInstalled() bool {
	_, err := exec.LookPath("gcloud")
	return err == nil
}

// command builds a gcloud command that is killed when ctx is cancelled. gcloud
// is a wrapper script, so its child can outlive it holding the output pipes;
// WaitDelay keeps a cancelled command from hanging on them.
func command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "gcloud", args...)
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

func HasAuth(ctx context.Context) bool {
	cmd := command(ctx, "auth", "print-access-token")
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	return cmd.Run() == nil
}

func HasADC(ctx context.Context) bool {
	cmd := command(ctx, "auth", "application-default", "print-access-token")
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	return cmd.Run() == nil
}

func AuthLoginCommand() *exec.Cmd {
	return exec.Command("gcloud", "auth", "login")
}

func ADCLoginCommand() *exec.Cmd {
	return exec.Command("gcloud", "auth", "application-default", "login")
}

func StartInstance(ctx context.Context, cfg config.Config) error {
	cmd := command(ctx, "compute", "instances", "start",
		cfg.VMName,
		"--project", cfg.ProjectID,
		"--zone", cfg.Zone,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("start instance: %s: %w", string(out), err)
	}
	return nil
}

func StopInstance(ctx context.Context, cfg config.Config) error {
	cmd := command(ctx, "compute", "instances", "stop",
		cfg.VMName,
		"--project", cfg.ProjectID,
		"--zone", cfg.Zone,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("stop instance: %s: %w", string(out), err)
	}
	return nil
}

func InstanceStatus(ctx context.Context, vmName, projectID, zone string) string {
	cmd := command(ctx, "compute", "instances", "describe",
		vmName,
		"--project", projectID,
		"--zone", zone,
		"--format=value(status)",
	)
	out, err := cmd.Output()
	if err != nil {
		return "UNKNOWN"
	}
	s := strings.TrimSpace(string(out))
	if s == "" {
		return "UNKNOWN"
	}
	return s
}

const (
	sshRetryInterval  = 5 * time.Second
	sshAttemptTimeout = 20 * time.Second
)

// WaitForSSH polls until an SSH connection through IAP succeeds or the
// timeout is reached. The onRetry callback is invoked before each retry so
// the caller can report progress.
func WaitForSSH(ctx context.Context, cfg config.Config, timeout time.Duration, onRetry func(attempt int, elapsed time.Duration)) error {
	start := time.Now()
	var lastErr string
	for attempt := 1; ; attempt++ {
		attemptCtx, cancel := context.WithTimeout(ctx, sshAttemptTimeout)
		cmd := command(attemptCtx, "compute", "ssh", cfg.VMName,
			"--project", cfg.ProjectID,
			"--zone", cfg.Zone,
			"--tunnel-through-iap",
			"--command=true",
			"--ssh-flag=-o ConnectTimeout=10",
			"--ssh-flag=-o StrictHostKeyChecking=no",
			"--ssh-flag=-o UserKnownHostsFile=/dev/null",
		)
		var stderr bytes.Buffer
		cmd.Stdin = nil
		cmd.Stdout = nil
		cmd.Stderr = &stderr
		err := cmd.Run()
		cancel()

		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if line := lastNonEmptyLine(stderr.String()); line != "" {
			lastErr = line
		}

		elapsed := time.Since(start)
		if elapsed+sshRetryInterval > timeout {
			if lastErr != "" {
				return fmt.Errorf("SSH not ready after %v (%d attempts): %s", elapsed.Round(time.Second), attempt, lastErr)
			}
			return fmt.Errorf("SSH not ready after %v (%d attempts)", elapsed.Round(time.Second), attempt)
		}

		if onRetry != nil {
			onRetry(attempt, elapsed)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(sshRetryInterval):
		}
	}
}

// lastNonEmptyLine returns the last non-blank line of s — used to surface the
// most relevant line of gcloud/ssh stderr in timeout error messages.
func lastNonEmptyLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" {
			return l
		}
	}
	return ""
}

func SSHCommand(cfg config.Config) *exec.Cmd {
	return exec.Command("gcloud", "compute", "ssh",
		cfg.VMName,
		"--project", cfg.ProjectID,
		"--zone", cfg.Zone,
		"--tunnel-through-iap",
	)
}

// RunSSHCommand executes a shell command on a remote VM via IAP tunnel
// and returns stdout. Stderr (which includes gcloud warnings) is kept
// separate so it does not pollute the command output.
func RunSSHCommand(ctx context.Context, cfg config.Config, remote string) (string, error) {
	cmd := command(ctx, "compute", "ssh",
		cfg.VMName,
		"--project", cfg.ProjectID,
		"--zone", cfg.Zone,
		"--tunnel-through-iap",
		fmt.Sprintf("--command=%s", remote),
		"--ssh-flag=-o StrictHostKeyChecking=no",
		"--ssh-flag=-o UserKnownHostsFile=/dev/null",
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		// Include stderr in error message for diagnostics
		errMsg := strings.TrimSpace(stderr.String())
		if errMsg == "" {
			errMsg = strings.TrimSpace(stdout.String())
		}
		return strings.TrimSpace(stdout.String()), fmt.Errorf("ssh command failed: %s: %w", errMsg, err)
	}
	return strings.TrimSpace(stdout.String()), nil
}
