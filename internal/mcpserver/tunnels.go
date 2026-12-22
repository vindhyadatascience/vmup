package mcpserver

import (
	"context"

	"github.com/vindhyadatascience/vmup/internal/core"
)

type tunnelJSON struct {
	VM         string `json:"vm"`
	LocalPort  string `json:"local_port"`
	RemotePort string `json:"remote_port"`
	URL        string `json:"url,omitempty"` // empty for a tunnel to the SSH port
	Error      string `json:"error,omitempty"`
}

func tunnelOf(t core.Tunnel) tunnelJSON {
	return tunnelJSON{VM: t.VM, LocalPort: t.Local, RemotePort: t.Remote, URL: t.URL()}
}

func tunnelsOf(ts []core.Tunnel) []tunnelJSON {
	out := []tunnelJSON{}
	for _, t := range ts {
		out = append(out, tunnelOf(t))
	}
	return out
}

func tunnelResultsOf(rs []core.TunnelResult) []tunnelJSON {
	out := []tunnelJSON{}
	for _, r := range rs {
		t := tunnelOf(r.Tunnel)
		if r.Err != nil {
			t.URL, t.Error = "", r.Err.Error()
		}
		out = append(out, t)
	}
	return out
}

type tunnelList struct {
	Tunnels []tunnelJSON `json:"tunnels"`
}

func (s *Server) addTunnelTools() {
	add(s, tool("tunnel_list", "List tunnels", "List the open tunnels to all VMs, with the local URL of each.", reads),
		func(ctx context.Context, c *call, _ noInput) (any, error) {
			ts, err := c.ListTunnels(ctx)
			if err != nil {
				return nil, err
			}
			return tunnelList{tunnelsOf(ts)}, nil
		})

	add(s, tool("tunnel_start", "Open tunnels",
		"Open a running VM's tunnels and return their local URLs. If the VM is stopped, use vm_start instead.", changes),
		func(ctx context.Context, c *call, in vmInput) (any, error) {
			rs, err := c.StartTunnels(ctx, in.Name)
			if err != nil {
				return nil, err
			}
			return tunnelList{tunnelResultsOf(rs)}, nil
		})

	add(s, tool("tunnel_stop", "Close tunnels", "Close all of a VM's tunnels. The VM keeps running, and costing money.", changes),
		func(ctx context.Context, c *call, in vmInput) (any, error) {
			if err := c.StopTunnels(ctx, in.Name); err != nil {
				return nil, err
			}
			return didf("The tunnels to %s are closed.", in.Name), nil
		})

	type transferInput struct {
		VM        string `json:"vm" jsonschema:"the VM's name"`
		Direction string `json:"direction" jsonschema:"up copies from this computer to the VM, down from the VM to this computer"`
		Local     string `json:"local" jsonschema:"path on this computer: absolute, or starting with ~/"`
		Remote    string `json:"remote" jsonschema:"path on the VM; ~/ is the user's home directory there"`
		Recurse   bool   `json:"recurse,omitempty" jsonschema:"needed to download a directory"`
		Compress  bool   `json:"compress,omitempty"`
	}
	add(s, tool("transfer", "Copy files",
		"Copy a file or directory between this computer and a running VM, overwriting what is there.", destroys),
		func(ctx context.Context, c *call, in transferInput) (any, error) {
			spec := core.TransferSpec{Local: in.Local, Remote: in.Remote, Recurse: in.Recurse, Compress: in.Compress}
			switch in.Direction {
			case "up":
				spec.Direction = core.Upload
			case "down":
				spec.Direction = core.Download
			default:
				return nil, &core.InvalidConfigError{Field: "direction", Reason: "use up or down"}
			}
			if !isLocalPath(in.Local) {
				return nil, &core.InvalidConfigError{Field: "local path", Reason: "use an absolute path, or one starting with ~/"}
			}
			if err := c.Transfer(ctx, in.VM, spec); err != nil {
				return nil, err
			}
			if spec.Direction == core.Upload {
				return didf("Copied %s to %s:%s.", in.Local, in.VM, in.Remote), nil
			}
			return didf("Copied %s:%s to %s.", in.VM, in.Remote, in.Local), nil
		})

	type transferTunnelInput struct {
		VM string `json:"vm" jsonschema:"the VM's name"`
	}
	add(s, tool("transfer_tunnel", "Open a tunnel for scp and rsync",
		"Open a tunnel to a running VM's SSH port and return ready-to-run scp, rsync and sftp commands. Better than transfer for large or repeated copies. "+
			"It stays open until tunnel_stop.", changes),
		func(ctx context.Context, c *call, in transferTunnelInput) (any, error) {
			t, err := c.OpenTransferTunnel(ctx, in.VM)
			if err != nil {
				return nil, err
			}
			return struct {
				Tunnel   tunnelJSON `json:"tunnel"`
				Commands []string   `json:"commands"`
			}{tunnelOf(t.Tunnel), t.Commands}, nil
		})
}
