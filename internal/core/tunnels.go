package core

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/vindhyadatascience/vmup/internal/config"
	"github.com/vindhyadatascience/vmup/internal/tunnel"
)

// Tunnel is a live tunnel from a local port to a port on a VM.
type Tunnel struct {
	VM     string
	Local  string
	Remote string
	PID    int
}

// IsTransfer reports whether the tunnel leads to the VM's SSH port, for
// copying files, rather than to one of its services.
func (t Tunnel) IsTransfer() bool { return t.Remote == tunnel.TransferRemotePort }

// URL is where a browser finds the service, or "" for a transfer tunnel.
func (t Tunnel) URL() string {
	if t.IsTransfer() {
		return ""
	}
	return "http://localhost:" + t.Local
}

// TunnelResult is the outcome of starting one tunnel.
type TunnelResult struct {
	Tunnel
	AlreadyUp bool  // it was running before
	Err       error // why it could not be started, or nil
}

// ListTunnels returns every VM's live tunnels, whichever process started them.
func (c *Core) ListTunnels(ctx context.Context) ([]Tunnel, error) {
	c.Tunnels.Refresh()
	var out []Tunnel
	for _, name := range config.ListProjects() {
		out = append(out, c.VMTunnels(name)...)
	}
	return out, ctx.Err()
}

// VMTunnels returns one VM's live tunnels as of the last time any operation
// looked for other processes' tunnels. It is cheap enough to call on every
// redraw.
func (c *Core) VMTunnels(name string) []Tunnel {
	var out []Tunnel
	for key, pid := range c.Tunnels.ActivePIDsForVM(name) {
		local, remote, _ := strings.Cut(key, ":")
		out = append(out, Tunnel{VM: name, Local: local, Remote: remote, PID: pid})
	}
	sort.Slice(out, func(i, j int) bool {
		if len(out[i].Local) != len(out[j].Local) {
			return len(out[i].Local) < len(out[j].Local)
		}
		return out[i].Local < out[j].Local
	})
	return out
}

// StartTunnels opens the VM's configured tunnels. The VM must be running, or
// it returns *NotRunningError; StartVM starts it first. A tunnel that fails
// does not fail the operation: see each TunnelResult.
func (c *Core) StartTunnels(ctx context.Context, name string) ([]TunnelResult, error) {
	cfg, err := LoadVM(name)
	if err != nil {
		return nil, err
	}
	status := c.GCloud.InstanceStatus(ctx, cfg)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if status != statusRunning {
		return nil, &NotRunningError{VM: name, Status: status}
	}
	return c.connect(ctx, cfg)
}

// StopTunnels closes all of the VM's tunnels, whichever process started them.
func (c *Core) StopTunnels(_ context.Context, name string) error {
	if _, err := LoadVM(name); err != nil {
		return err
	}
	c.Tunnels.StopAll(name)
	return nil
}

// connect waits until the VM accepts SSH connections and opens its tunnels.
func (c *Core) connect(ctx context.Context, cfg config.Config) ([]TunnelResult, error) {
	if err := c.waitForSSH(ctx, cfg); err != nil {
		return nil, err
	}
	c.step(cfg.VMName, "SSH is ready.")
	return c.openTunnels(ctx, cfg)
}

func (c *Core) waitForSSH(ctx context.Context, cfg config.Config) error {
	c.step(cfg.VMName, "Waiting for SSH to become available...")
	err := c.GCloud.WaitForSSH(ctx, cfg, c.SSHTimeout, func(attempt int, elapsed time.Duration) {
		c.emit(WaitingForSSH{VM: cfg.VMName, Attempt: attempt, Elapsed: elapsed})
	})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return &SSHError{VM: cfg.VMName, Err: err}
	}
	return nil
}

func (c *Core) openTunnels(ctx context.Context, cfg config.Config) ([]TunnelResult, error) {
	c.step(cfg.VMName, "Starting SSH tunnels...")
	c.Tunnels.Refresh()
	var results []TunnelResult
	for _, pp := range cfg.PortMappings() {
		if err := ctx.Err(); err != nil {
			return results, err
		}
		key := pp.Local + ":" + pp.Remote
		_, up := c.Tunnels.ActivePIDsForVM(cfg.VMName)[key]
		err := c.Tunnels.StartTunnel(cfg, pp)
		if err != nil {
			c.emit(TunnelFailed{VM: cfg.VMName, Local: pp.Local, Remote: pp.Remote, Err: err})
		} else {
			c.emit(TunnelStarted{VM: cfg.VMName, Local: pp.Local, Remote: pp.Remote})
		}
		r := TunnelResult{
			Tunnel:    Tunnel{VM: cfg.VMName, Local: pp.Local, Remote: pp.Remote, PID: c.Tunnels.ActivePIDsForVM(cfg.VMName)[key]},
			AlreadyUp: up && err != nil,
			Err:       err,
		}
		if r.AlreadyUp {
			r.Err = nil
		}
		results = append(results, r)
	}
	return results, nil
}
