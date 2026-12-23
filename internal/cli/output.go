package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/vindhyadatascience/vmup/internal/config"
	"github.com/vindhyadatascience/vmup/internal/core"
)

// The types below are what --json prints. Members may be added, but not renamed
// or removed.

type vmJSON struct {
	Name         string       `json:"name"`
	Status       string       `json:"status"`
	StatusError  string       `json:"status_error,omitempty"`
	ProjectID    string       `json:"project_id"`
	Region       string       `json:"region"`
	Zone         string       `json:"zone"`
	MachineType  string       `json:"machine_type"`
	Image        string       `json:"image"`
	ImageProject string       `json:"image_project"`
	BootDiskGB   int          `json:"boot_disk_gb"`
	Username     string       `json:"username"`
	UserDomain   string       `json:"user_domain"`
	Password     string       `json:"password,omitempty"` // only if asked for
	Ports        []portJSON   `json:"ports"`
	Disks        []vmDiskJSON `json:"disks"`
	Tunnels      []tunnelJSON `json:"tunnels"`
}

type portJSON struct {
	Local  int `json:"local"`
	Remote int `json:"remote"`
}

type vmDiskJSON struct {
	Name   string `json:"name"`
	SizeGB int    `json:"size_gb"`
	Mode   string `json:"mode"`
}

type tunnelJSON struct {
	VM         string `json:"vm"`
	LocalPort  int    `json:"local_port"`
	RemotePort int    `json:"remote_port"`
	PID        int    `json:"pid,omitempty"`
	URL        string `json:"url,omitempty"`
	Error      string `json:"error,omitempty"` // why it could not be started
}

type diskJSON struct {
	Name        string   `json:"name"`
	Status      string   `json:"status"`
	StatusError string   `json:"status_error,omitempty"`
	ProjectID   string   `json:"project_id"`
	Zone        string   `json:"zone"`
	Type        string   `json:"type"`
	SizeGB      int      `json:"size_gb"`
	AttachedTo  []string `json:"attached_to"`
	Mode        string   `json:"mode,omitempty"`
}

func toVM(vm core.VM) vmJSON {
	cfg := vm.Config
	out := vmJSON{
		Name: cfg.VMName, Status: vm.Status, StatusError: errText(vm.StatusErr),
		ProjectID: cfg.ProjectID, Region: cfg.Region, Zone: cfg.Zone, MachineType: cfg.MachineType,
		Image: cfg.Image, ImageProject: cfg.ImageProject, BootDiskGB: number(cfg.BootDiskSize),
		Username: cfg.Username, UserDomain: cfg.UserDomain,
		Ports: []portJSON{}, Disks: []vmDiskJSON{}, Tunnels: toTunnels(vm.Tunnels),
	}
	for _, p := range cfg.PortMappings() {
		out.Ports = append(out.Ports, portJSON{number(p.Local), number(p.Remote)})
	}
	for _, d := range vm.Disks {
		out.Disks = append(out.Disks, vmDiskJSON{d.Config.Name, number(d.SizeGB), d.Mode})
	}
	return out
}

func toDisk(d core.Disk) diskJSON {
	return diskJSON{
		Name: d.Config.Name, Status: d.Status, StatusError: errText(d.StatusErr),
		ProjectID: d.Config.ProjectID, Zone: d.Config.Zone,
		Type: cmp.Or(d.DiskType, d.Config.DiskType), SizeGB: number(cmp.Or(d.SizeGB, d.Config.SizeGB)),
		AttachedTo: append([]string{}, d.Users...), Mode: d.Mode,
	}
}

func toTunnel(t core.Tunnel) tunnelJSON {
	return tunnelJSON{VM: t.VM, LocalPort: number(t.Local), RemotePort: number(t.Remote), PID: t.PID, URL: t.URL()}
}

func toTunnels(ts []core.Tunnel) []tunnelJSON {
	out := []tunnelJSON{}
	for _, t := range ts {
		out = append(out, toTunnel(t))
	}
	return out
}

// tunnelResults converts the outcome of starting tunnels. The error says which
// of them failed, if any did.
func tunnelResults(rs []core.TunnelResult) ([]tunnelJSON, error) {
	out := []tunnelJSON{}
	var failed []string
	for _, r := range rs {
		t := toTunnel(r.Tunnel)
		if r.Err != nil {
			t.PID, t.URL, t.Error = 0, "", r.Err.Error()
			failed = append(failed, r.Local+":"+r.Remote)
		}
		out = append(out, t)
	}
	if failed != nil {
		return out, fmt.Errorf("could not start %d of %d tunnels: %s", len(failed), len(rs), strings.Join(failed, ", "))
	}
	return out, nil
}

// number converts a number core keeps as text; 0 means it is not known.
func number(s string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return n
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (a *app) printJSON(v any) {
	enc := json.NewEncoder(a.out)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

// table writes rows in aligned columns.
func table(w io.Writer, rows ...[]string) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, r := range rows {
		fmt.Fprintln(tw, strings.Join(r, "\t"))
	}
	_ = tw.Flush()
}

// say returns a text result of one line.
func say(format string, args ...any) func(io.Writer) {
	return func(w io.Writer) { fmt.Fprintf(w, format+"\n", args...) }
}

func dash(s string) string { return cmp.Or(s, "-") }

func writeVMs(w io.Writer, vms []vmJSON) {
	if len(vms) == 0 {
		fmt.Fprintln(w, "No VMs.")
		return
	}
	rows := [][]string{{"NAME", "STATUS", "PROJECT", "ZONE", "MACHINE TYPE", "DISKS", "TUNNELS"}}
	for _, vm := range vms {
		var disks, tunnels []string
		for _, d := range vm.Disks {
			disks = append(disks, d.Name)
		}
		for _, t := range vm.Tunnels {
			tunnels = append(tunnels, fmt.Sprintf("%d:%d", t.LocalPort, t.RemotePort))
		}
		rows = append(rows, []string{vm.Name, vm.Status, vm.ProjectID, vm.Zone, vm.MachineType,
			dash(strings.Join(disks, ",")), dash(strings.Join(tunnels, ","))})
	}
	table(w, rows...)
}

func writeVM(w io.Writer, vm vmJSON) {
	rows := [][]string{
		{"Name:", vm.Name},
		{"Status:", vm.Status},
		{"Project:", vm.ProjectID},
		{"Zone:", vm.Zone},
		{"Machine type:", vm.MachineType},
		{"Image:", vm.ImageProject + "/" + vm.Image},
		{"Boot disk:", fmt.Sprintf("%d GB", vm.BootDiskGB)},
		{"Username:", vm.Username},
	}
	if vm.Password != "" {
		rows = append(rows, []string{"Password:", vm.Password})
	}
	for _, p := range vm.Ports {
		rows = append(rows, []string{"Port:", fmt.Sprintf("%d -> %d", p.Local, p.Remote)})
	}
	for _, d := range vm.Disks {
		rows = append(rows, []string{"Data disk:", fmt.Sprintf("%s (%d GB, %s)", d.Name, d.SizeGB, d.Mode)})
	}
	table(w, rows...)
	fmt.Fprintln(w)
	writeTunnels(w, vm.Tunnels)
}

func writeTunnels(w io.Writer, ts []tunnelJSON) {
	if len(ts) == 0 {
		fmt.Fprintln(w, "No tunnels.")
		return
	}
	rows := [][]string{{"VM", "LOCAL PORT", "REMOTE PORT", "PID", "URL"}}
	for _, t := range ts {
		pid, url := "-", dash(t.URL)
		if t.PID != 0 {
			pid = strconv.Itoa(t.PID)
		}
		if t.Error != "" {
			url = "failed: " + t.Error
		}
		rows = append(rows, []string{t.VM, strconv.Itoa(t.LocalPort), strconv.Itoa(t.RemotePort), pid, url})
	}
	table(w, rows...)
}

func writeDisks(w io.Writer, disks []diskJSON) {
	if len(disks) == 0 {
		fmt.Fprintln(w, "No data disks.")
		return
	}
	rows := [][]string{{"NAME", "STATUS", "PROJECT", "ZONE", "TYPE", "SIZE", "ATTACHED TO"}}
	for _, d := range disks {
		rows = append(rows, []string{d.Name, d.Status, d.ProjectID, d.Zone, d.Type,
			fmt.Sprintf("%d GB", d.SizeGB), dash(strings.Join(d.AttachedTo, ","))})
	}
	table(w, rows...)
}

// describePlan shows what the user is about to agree to.
func describePlan(ctx context.Context, w io.Writer, c *core.Core, q core.Question) {
	switch {
	case q.Plan != nil && q.Plan.Create:
		cfg := q.Plan.Config
		machine := cfg.MachineType
		if usd := c.GCloud.HourlyRate(ctx, cfg); usd > 0 {
			machine += fmt.Sprintf(" (about $%.3f/hour while it runs)", usd)
		}
		table(w, []string{"Project:", cfg.ProjectID}, []string{"Zone:", cfg.Zone},
			[]string{"Machine type:", machine}, []string{"Image:", cfg.ImageProject + "/" + cfg.Image},
			[]string{"Boot disk:", cfg.BootDiskSize + " GB"}, []string{"Ports:", dash(cfg.PortMapping)},
			[]string{"IAP access:", iapUser(cfg)})
	case q.Plan != nil:
		for _, ch := range q.Plan.Changes {
			fmt.Fprintf(w, "  %s: %s -> %s\n", ch.Field, ch.From, ch.To)
		}
	case q.DiskPlan != nil && q.DiskPlan.MonthlyUSD > 0:
		fmt.Fprintf(w, "The disk will cost about $%.2f/month.\n", q.DiskPlan.MonthlyUSD)
	}
}

func iapUser(cfg config.Config) string { return cfg.Username + "@" + cfg.UserDomain }
