package core

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/vindhyadatascience/vmup/internal/config"
	"github.com/vindhyadatascience/vmup/internal/gcloud"
	"github.com/vindhyadatascience/vmup/internal/tunnel"
)

// TransferSpec describes one copy between this machine and a VM.
type TransferSpec = gcloud.TransferSpec

// Direction says which way a transfer goes.
type Direction = gcloud.Direction

const (
	Upload   = gcloud.Upload   // this machine to the VM
	Download = gcloud.Download // the VM to this machine
)

// transferPort is where the search for a free local port starts.
const transferPort = 2222

// Transfer copies files to or from a VM through IAP, overwriting what is there.
// Uploading a directory sets Recurse by itself; downloading one needs it set.
func (c *Core) Transfer(ctx context.Context, vm string, spec TransferSpec) error {
	cfg, err := LoadVM(vm)
	if err != nil {
		return err
	}
	if spec, err = CheckTransfer(spec); err != nil {
		return err
	}
	if err := c.checkLogin(ctx); err != nil {
		return err
	}

	c.step(vm, gcloud.DescribeTransfer(cfg, spec))
	out := NewLineWriter(func(line string, replace bool) {
		c.emit(Output{VM: vm, Line: line, Replace: replace})
	})
	err = c.GCloud.Copy(ctx, cfg, spec, out)
	out.Flush()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return fmt.Errorf("copy failed: %w", err)
	}
	return nil
}

// CheckTransfer returns spec as Transfer would use it, or *InvalidConfigError.
func CheckTransfer(spec TransferSpec) (TransferSpec, error) {
	if spec.Local = strings.TrimSpace(spec.Local); spec.Local == "" {
		return spec, &InvalidConfigError{Field: "local path", Reason: "it is empty"}
	}
	if strings.TrimSpace(spec.Remote) == "" {
		return spec, &InvalidConfigError{Field: "remote path", Reason: "it is empty"}
	}
	if spec.Direction == Upload {
		info, err := os.Stat(config.CanonicalPath(spec.Local))
		if err != nil {
			return spec, &InvalidConfigError{Field: "local path", Reason: err.Error()}
		}
		spec.Recurse = spec.Recurse || info.IsDir()
	}
	return spec, nil
}

// TransferTunnel is a tunnel to a VM's SSH port, for the user's own tools.
type TransferTunnel struct {
	Tunnel
	Commands []string // ready-to-run scp, rsync and sftp commands
}

// OpenTransferTunnel opens a tunnel to the VM's SSH port, or returns the one it
// has. It stays up when this process ends, unless CloseTransferTunnels or
// StopTunnels closes it.
func (c *Core) OpenTransferTunnel(ctx context.Context, vm string) (TransferTunnel, error) {
	cfg, err := LoadVM(vm)
	if err != nil {
		return TransferTunnel{}, err
	}
	if err := c.checkLogin(ctx); err != nil {
		return TransferTunnel{}, err
	}
	c.Tunnels.Refresh()
	if t, ok := c.ReuseTransferTunnel(vm); ok {
		return t, nil
	}
	port := c.Tunnels.FreeTransferPort(transferPort)
	c.step(vm, fmt.Sprintf("Opening IAP tunnel localhost:%s → %s:22 ...", port, vm))
	if err := c.Tunnels.StartTransferTunnel(cfg, port); err != nil {
		return TransferTunnel{}, fmt.Errorf("open transfer tunnel: %w", err)
	}
	return c.transferTunnel(cfg, port), nil
}

// ReuseTransferTunnel returns the VM's transfer tunnel if it has one, at once.
// From then on CloseTransferTunnels closes it, whichever process opened it.
func (c *Core) ReuseTransferTunnel(vm string) (TransferTunnel, bool) {
	cfg, err := LoadVM(vm)
	if err != nil {
		return TransferTunnel{}, false
	}
	port := c.Tunnels.ReuseTransferTunnel(vm)
	if port == "" {
		return TransferTunnel{}, false
	}
	return c.transferTunnel(cfg, port), true
}

func (c *Core) transferTunnel(cfg config.Config, port string) TransferTunnel {
	remote := tunnel.TransferRemotePort
	return TransferTunnel{
		Tunnel: Tunnel{VM: cfg.VMName, Local: port, Remote: remote,
			PID: c.Tunnels.ActivePIDsForVM(cfg.VMName)[port+":"+remote]},
		Commands: gcloud.TransferCommands(cfg, port),
	}
}

// CloseTransferTunnels closes the transfer tunnels this process opened or
// reused, leaving service tunnels and other processes' tunnels running.
func (c *Core) CloseTransferTunnels() { c.Tunnels.StopTransferTunnels() }

// CloseTransferTunnel closes the VM's transfer tunnel, whichever process opened
// it.
func (c *Core) CloseTransferTunnel(vm string) { c.Tunnels.StopTransferTunnel(vm) }

// SSHCommand returns the command that opens a shell on the VM. It needs a
// terminal.
func SSHCommand(vm string) (*exec.Cmd, error) {
	cfg, err := LoadVM(vm)
	if err != nil {
		return nil, err
	}
	return gcloud.SSHCommand(cfg), nil
}

// TunnelSSHCommand returns the command that opens a shell on the VM through its
// transfer tunnel on a local port. It needs a terminal.
func TunnelSSHCommand(vm, localPort string) (*exec.Cmd, error) {
	cfg, err := LoadVM(vm)
	if err != nil {
		return nil, err
	}
	return gcloud.TunnelSSHCommand(cfg, localPort), nil
}
