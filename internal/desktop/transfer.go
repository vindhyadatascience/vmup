package desktop

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/vindhyadatascience/vmup/internal/core"
)

// Copy describes files to copy between this computer and a VM.
type Copy struct {
	VM       string `json:"vm"`
	Download bool   `json:"download"` // from the VM to this computer
	Local    string `json:"local"`
	Remote   string `json:"remote"`
	Recurse  bool   `json:"recurse"` // needed to download a directory
	Compress bool   `json:"compress"`
}

// CopyFiles copies files to or from a VM, overwriting what is there.
func (a *App) CopyFiles(cp Copy) (int, error) {
	spec := core.TransferSpec{Local: cp.Local, Remote: strings.TrimSpace(cp.Remote), Recurse: cp.Recurse, Compress: cp.Compress, Progress: true}
	from, to := cp.Local, cp.VM
	if cp.Download {
		spec.Direction = core.Download
		from, to = cp.Remote, "this computer"
	}
	spec, err := core.CheckTransfer(spec)
	if err != nil {
		return 0, err
	}
	title := "Copy " + filepath.Base(strings.TrimSpace(from)) + " to " + to
	return a.start(target{vm: cp.VM, copies: true}, title, func(ctx context.Context, c *core.Core, _ *operation) error {
		return c.Transfer(ctx, cp.VM, spec)
	})
}

// OpenTransferTunnel opens a tunnel to a VM's SSH port, for the user's own
// tools. TransferCommands says how to use it.
func (a *App) OpenTransferTunnel(vm string) (int, error) {
	return a.start(target{vm: vm, tunnels: true}, "Open transfer tunnel to "+vm, func(ctx context.Context, c *core.Core, _ *operation) error {
		_, err := c.OpenTransferTunnel(ctx, vm)
		return err
	})
}

// CloseTransferTunnel closes it again.
func (a *App) CloseTransferTunnel(vm string) {
	a.core.CloseTransferTunnel(vm)
	a.refreshTunnels()
}

// TransferCommands returns commands that copy files through a VM's transfer
// tunnel, or none if it has no such tunnel.
func (a *App) TransferCommands(vm string) []string {
	t, _ := a.core.ReuseTransferTunnel(vm)
	return append([]string{}, t.Commands...)
}
