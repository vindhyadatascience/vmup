package desktop

import (
	"cmp"

	"github.com/vindhyadatascience/vmup/internal/config"
	"github.com/vindhyadatascience/vmup/internal/core"
)

// State is everything the user interface shows, apart from the log lines.
type State struct {
	// Seq grows with every state emitted, so that a late one can be told.
	Seq       int        `json:"seq"`
	Version   string     `json:"version"`
	Preflight *Preflight `json:"preflight"` // null until checked
	VMs       []VM       `json:"vms"`
	Disks     []DataDisk `json:"disks"`
	Settings  Settings   `json:"settings"`
	// Loaded is false until the VMs and disks have been read once.
	Loaded     bool `json:"loaded"`
	Refreshing bool `json:"refreshing"`
	// Ops are the running and recent operations, newest first.
	Ops []Op `json:"ops"`
	// Terminals are those in the app, oldest first.
	Terminals []Terminal `json:"terminals"`
	Question  *Question  `json:"question"` // waiting for Answer, or null
}

// Preflight says which prerequisites are in place.
type Preflight struct {
	GCloudInstalled bool `json:"gcloudInstalled"`
	LoggedIn        bool `json:"loggedIn"`
	ADC             bool `json:"adc"` // application default credentials
	Ready           bool `json:"ready"`
}

// VMState sums up a VM's Compute Engine status.
type VMState string

const (
	VMRunning  VMState = "running"
	VMStopped  VMState = "stopped"
	VMChanging VMState = "changing" // starting or stopping
	VMUnknown  VMState = "unknown"
)

// VM is a VM and its tunnels.
type VM struct {
	Name        string  `json:"name"`
	State       VMState `json:"state"`
	Status      string  `json:"status"`                // as Compute Engine calls it
	StatusError string  `json:"statusError,omitempty"` // why it could not be read
	Project     string  `json:"project"`
	Zone        string  `json:"zone"`
	MachineType string  `json:"machineType"`
	Image       string  `json:"image"`
	BootDiskGB  string  `json:"bootDiskGB"`
	Username    string  `json:"username"`
	Disks       []Disk  `json:"disks"`
	Ports       []Port  `json:"ports"`

	configured []config.PortPair
	portNames  map[string]string
}

// Disk is an attached data disk.
type Disk struct {
	Name     string `json:"name"`
	SizeGB   string `json:"sizeGB"`
	ReadOnly bool   `json:"readOnly"`
}

// Port is a port mapping of a VM, or a live tunnel outside its mappings.
type Port struct {
	Local  string `json:"local"`
	Remote string `json:"remote"`
	Label  string `json:"label,omitempty"` // what the user calls it
	Up     bool   `json:"up"`              // there is a live tunnel
	URL    string `json:"url,omitempty"`   // where a browser finds the service, if up
}

// DataDisk is a data disk vmup manages, attached or not.
type DataDisk struct {
	Name        string   `json:"name"`
	Project     string   `json:"project"`
	Zone        string   `json:"zone"`
	Type        string   `json:"type"`
	SizeGB      string   `json:"sizeGB"`
	Status      string   `json:"status"` // as Compute Engine calls it
	StatusError string   `json:"statusError,omitempty"`
	Users       []string `json:"users"`     // the VMs it is attached to
	ReadOnly    bool     `json:"readOnly"`  // attached so that several VMs can use it
	Formatted   bool     `json:"formatted"` // vmup has put a filesystem on it
}

func newDataDisk(d core.Disk) DataDisk {
	out := DataDisk{
		Name:      d.Config.Name,
		Project:   d.Config.ProjectID,
		Zone:      d.Config.Zone,
		Type:      cmp.Or(d.DiskType, d.Config.DiskType),
		SizeGB:    cmp.Or(d.SizeGB, d.Config.SizeGB),
		Status:    d.Status,
		Users:     append([]string{}, d.Users...),
		ReadOnly:  d.Mode == "ro",
		Formatted: d.Config.Formatted == "true",
	}
	if d.StatusErr != nil {
		out.StatusError = d.StatusErr.Error()
	}
	return out
}

func newVM(vm core.VM) VM {
	cfg := vm.Config
	out := VM{
		Name:        cfg.VMName,
		Status:      vm.Status,
		State:       stateOf(vm.Status),
		Project:     cfg.ProjectID,
		Zone:        cfg.Zone,
		MachineType: cfg.MachineType,
		Image:       cfg.Image,
		BootDiskGB:  cfg.BootDiskSize,
		Username:    cfg.Username,
		Disks:       []Disk{},
		configured:  cfg.PortMappings(),
		portNames:   cfg.PortNames(),
	}
	if vm.StatusErr != nil {
		out.StatusError = vm.StatusErr.Error()
	}
	for _, d := range vm.Disks {
		out.Disks = append(out.Disks, Disk{Name: d.Config.Name, SizeGB: d.SizeGB, ReadOnly: d.Mode == "ro"})
	}
	out.Ports = mergePorts(out.configured, out.portNames, vm.Tunnels)
	return out
}

func stateOf(status string) VMState {
	switch status {
	case "RUNNING":
		return VMRunning
	case "TERMINATED", "STOPPED", "SUSPENDED":
		return VMStopped
	case "PROVISIONING", "STAGING", "STOPPING", "SUSPENDING", "REPAIRING", "PENDING_STOP":
		return VMChanging
	}
	return VMUnknown
}

// mergePorts lists the configured mappings, then other live tunnels.
func mergePorts(configured []config.PortPair, names map[string]string, live []core.Tunnel) []Port {
	ports := make([]Port, 0, len(configured))
	index := make(map[config.PortPair]int)
	for _, pp := range configured {
		if _, dup := index[pp]; !dup {
			index[pp] = len(ports)
			ports = append(ports, Port{Local: pp.Local, Remote: pp.Remote, Label: names[pp.Local]})
		}
	}
	for _, t := range live {
		p := Port{Local: t.Local, Remote: t.Remote, Up: true, URL: t.URL()}
		if i, ok := index[config.PortPair{Local: t.Local, Remote: t.Remote}]; ok {
			p.Label = ports[i].Label
			ports[i] = p
		} else {
			ports = append(ports, p)
		}
	}
	return ports
}

func (vm VM) tunnelsUp() int {
	n := 0
	for _, p := range vm.Ports {
		if p.Up {
			n++
		}
	}
	return n
}
