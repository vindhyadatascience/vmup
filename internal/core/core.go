// Package core is vmup without a user interface: it checks prerequisites,
// lists VMs, creates, updates, starts, stops and destroys them, and manages
// their tunnels, data disks and file transfers. Every front end drives this package; none of it prints.
//
// Operations are methods on Core that take a context and return a typed result
// and an error. Errors callers may want to act on (*AuthError, *BusyError,
// *DeclinedError, *NotFoundError, ...) are typed for errors.As, and their
// Error text is fit to show a user.
//
// Long operations report progress through Core.Events. Costly or destructive
// ones first put a Question to Core.Confirm; with a nil Confirm the answer is
// no, so an unattended caller cannot create or destroy anything by accident.
//
// Several vmup processes may run at once. Terraform operations hold a per-VM
// or per-disk lock across processes and fail at once with *BusyError if it is taken, and
// tunnels are found through PID files in the data directory, so each process
// sees the tunnels the others started.
package core

import (
	"context"
	"io"
	"sync"
	"time"

	"github.com/vindhyadatascience/vmup/internal/config"
	"github.com/vindhyadatascience/vmup/internal/gcloud"
	"github.com/vindhyadatascience/vmup/internal/terraform"
	"github.com/vindhyadatascience/vmup/internal/tunnel"
)

// GCloud is what core needs from Google Cloud.
type GCloud interface {
	Installed() bool
	HasAuth(ctx context.Context) bool
	HasADC(ctx context.Context) bool

	// InstanceStatus returns the instance's status, or "UNKNOWN".
	InstanceStatus(ctx context.Context, cfg config.Config) string
	StartInstance(ctx context.Context, cfg config.Config) error
	StopInstance(ctx context.Context, cfg config.Config) error
	WaitForSSH(ctx context.Context, cfg config.Config, timeout time.Duration, onRetry func(attempt int, elapsed time.Duration)) error

	// Instances and Disks return everything in a project, by name.
	Instances(ctx context.Context, projectID string) (map[string]gcloud.InstanceInfo, error)
	Disks(ctx context.Context, projectID string) (map[string]gcloud.DiskInfo, error)

	// Disk returns one disk, or an error wrapping gcloud.ErrDiskNotFound.
	Disk(ctx context.Context, cfg config.DiskConfig) (gcloud.DiskInfo, error)
	// AttachDisk attaches a disk to a VM in mode "rw" or "ro".
	AttachDisk(ctx context.Context, vm config.Config, disk, mode string) error
	DetachDisk(ctx context.Context, vm config.Config, disk string) error

	// BootDisk returns the name and size of a VM's boot disk, or an error
	// wrapping gcloud.ErrInstanceNotFound if there is no such VM.
	BootDisk(ctx context.Context, vm config.Config) (name string, sizeGB int, err error)
	// GrowDisk makes a disk in the VM's project and zone larger, in use or not.
	GrowDisk(ctx context.Context, vm config.Config, disk string, sizeGB int) error

	// These run on the VM, over SSH.
	GrowRootFilesystem(ctx context.Context, vm config.Config) error
	FindDiskDevice(ctx context.Context, vm config.Config, disk string, onRetry func(attempt int)) (string, error)
	// FilesystemType returns "" for a blank device.
	FilesystemType(ctx context.Context, vm config.Config, device string) (string, error)
	FormatDisk(ctx context.Context, vm config.Config, device, fsType string) error
	MountDisk(ctx context.Context, vm config.Config, device, mountPoint, mode string) error
	UnmountDisk(ctx context.Context, vm config.Config, device string) error
	ConfigureFstab(ctx context.Context, vm config.Config, device, mountPoint, fsType, mode string) error
	SetMountOwnership(ctx context.Context, vm config.Config, mountPoint, owner string) error

	// Copy runs one scp transfer, sending its output to out.
	Copy(ctx context.Context, vm config.Config, spec TransferSpec, out io.Writer) error

	// What there is to choose from when creating a VM.
	Catalog

	// HourlyRate estimates a machine type's price in USD, or 0 if unknown.
	HourlyRate(ctx context.Context, cfg config.Config) float64
}

// Terraform installs terraform and opens working directories.
type Terraform interface {
	// InstalledPath returns the terraform binary's path, or "".
	InstalledPath() string
	EnsureInstalled(ctx context.Context) (string, error)
	// Open prepares to run the binary at execPath in dir, sending terraform's
	// output to out.
	Open(dir, execPath string, out io.Writer) (Workspace, error)
}

// Workspace runs terraform in one directory.
type Workspace interface {
	Init(ctx context.Context) error
	Apply(ctx context.Context) error
	Destroy(ctx context.Context) error
	Import(ctx context.Context, address, id string) error
}

// TunnelManager runs tunnel processes; *tunnel.Manager implements it.
type TunnelManager interface {
	// Refresh picks up tunnels other processes started or stopped.
	Refresh()
	StartTunnel(cfg config.Config, pp config.PortPair) error
	StopTunnel(vmName string, pp config.PortPair)
	StopAll(vmName string)
	// ActivePIDsForVM maps "local:remote" to the PID of each live tunnel.
	ActivePIDsForVM(vmName string) map[string]int

	StartTransferTunnel(cfg config.Config, localPort string) error
	StopTransferTunnels()
	StopTransferTunnel(vmName string)
	FreeTransferPort(start int) string
	ReuseTransferTunnel(vmName string) string
}

// Core holds what the operations need. Set the fields before the first
// operation; after that a Core is safe for concurrent use.
type Core struct {
	GCloud    GCloud
	Terraform Terraform
	Tunnels   TunnelManager

	// FrontEnd names the program using core ("tui", "cli", ...), so that a
	// BusyError in another process can say who holds the lock.
	FrontEnd string

	// Events receives progress, one event at a time and in order; nil discards
	// it. It must return promptly and must not call back into Core.
	Events func(Event)

	// Confirm answers a Question before a costly or destructive step. nil
	// means no.
	Confirm func(Question) bool

	// DataRoot, if set, is a directory SetDataDir may not lead out of. It keeps
	// a Core over a pretend cloud away from the user's real VMs.
	DataRoot string

	// SSHTimeout is how long to wait for a VM to accept SSH connections.
	SSHTimeout time.Duration

	emitMu sync.Mutex
}

// DefaultSSHTimeout is generous even for an instance that is already running:
// the first connection can wait on key propagation and IAP warm-up, and a new
// VM is reset once after creation. A VM that is ready answers at once.
const DefaultSSHTimeout = 120 * time.Second

// New returns a Core that drives the real gcloud and terraform.
func New(frontEnd string) *Core {
	return &Core{
		GCloud:     realGCloud{},
		Terraform:  realTerraform{},
		Tunnels:    tunnel.NewManager(),
		FrontEnd:   frontEnd,
		SSHTimeout: DefaultSSHTimeout,
	}
}

// WithConfirm returns a Core like c that puts its questions to confirm.
func (c *Core) WithConfirm(confirm func(Question) bool) *Core {
	return &Core{
		GCloud:     c.GCloud,
		Terraform:  c.Terraform,
		Tunnels:    c.Tunnels,
		FrontEnd:   c.FrontEnd,
		Events:     c.Events,
		Confirm:    confirm,
		DataRoot:   c.DataRoot,
		SSHTimeout: c.SSHTimeout,
	}
}

func (c *Core) emit(e Event) {
	if c.Events == nil {
		return
	}
	c.emitMu.Lock()
	defer c.emitMu.Unlock()
	c.Events(e)
}

func (c *Core) step(vm, text string) { c.emit(Step{VM: vm, Text: text}) }

func (c *Core) confirm(q Question) error {
	if c.Confirm != nil && c.Confirm(q) {
		return nil
	}
	return &DeclinedError{Action: q.Action, VM: q.VM, Disk: q.Disk}
}

type realGCloud struct{ realCatalog }

func (realGCloud) Installed() bool                  { return gcloud.IsInstalled() }
func (realGCloud) HasAuth(ctx context.Context) bool { return gcloud.HasAuth(ctx) }
func (realGCloud) HasADC(ctx context.Context) bool  { return gcloud.HasADC(ctx) }

func (realGCloud) InstanceStatus(ctx context.Context, cfg config.Config) string {
	return gcloud.InstanceStatus(ctx, cfg.VMName, cfg.ProjectID, cfg.Zone)
}

func (realGCloud) StartInstance(ctx context.Context, cfg config.Config) error {
	return gcloud.StartInstance(ctx, cfg)
}

func (realGCloud) StopInstance(ctx context.Context, cfg config.Config) error {
	return gcloud.StopInstance(ctx, cfg)
}

func (realGCloud) WaitForSSH(ctx context.Context, cfg config.Config, timeout time.Duration, onRetry func(int, time.Duration)) error {
	return gcloud.WaitForSSH(ctx, cfg, timeout, onRetry)
}

func (realGCloud) Instances(ctx context.Context, projectID string) (map[string]gcloud.InstanceInfo, error) {
	return gcloud.FetchInstancesByProject(ctx, projectID)
}

func (realGCloud) Disks(ctx context.Context, projectID string) (map[string]gcloud.DiskInfo, error) {
	return gcloud.FetchDisksByProject(ctx, projectID)
}

func (realGCloud) Disk(ctx context.Context, cfg config.DiskConfig) (gcloud.DiskInfo, error) {
	return gcloud.FetchDisk(ctx, cfg)
}

func (realGCloud) AttachDisk(ctx context.Context, vm config.Config, disk, mode string) error {
	return gcloud.AttachDisk(ctx, vm, disk, mode)
}

func (realGCloud) DetachDisk(ctx context.Context, vm config.Config, disk string) error {
	return gcloud.DetachDisk(ctx, vm, disk)
}

func (realGCloud) BootDisk(ctx context.Context, vm config.Config) (string, int, error) {
	return gcloud.FetchBootDisk(ctx, vm)
}

func (realGCloud) GrowDisk(ctx context.Context, vm config.Config, disk string, sizeGB int) error {
	return gcloud.GrowDisk(ctx, vm, disk, sizeGB)
}

func (realGCloud) GrowRootFilesystem(ctx context.Context, vm config.Config) error {
	return gcloud.GrowRootFilesystem(ctx, vm)
}

func (realGCloud) FindDiskDevice(ctx context.Context, vm config.Config, disk string, onRetry func(int)) (string, error) {
	return gcloud.FindDiskDevice(ctx, vm, disk, onRetry)
}

func (realGCloud) FilesystemType(ctx context.Context, vm config.Config, device string) (string, error) {
	return gcloud.FilesystemType(ctx, vm, device)
}

func (realGCloud) FormatDisk(ctx context.Context, vm config.Config, device, fsType string) error {
	return gcloud.FormatDisk(ctx, vm, device, fsType)
}

func (realGCloud) MountDisk(ctx context.Context, vm config.Config, device, mountPoint, mode string) error {
	return gcloud.MountDisk(ctx, vm, device, mountPoint, mode)
}

func (realGCloud) UnmountDisk(ctx context.Context, vm config.Config, device string) error {
	return gcloud.UnmountDisk(ctx, vm, device)
}

func (realGCloud) ConfigureFstab(ctx context.Context, vm config.Config, device, mountPoint, fsType, mode string) error {
	return gcloud.ConfigureFstab(ctx, vm, device, mountPoint, fsType, mode)
}

func (realGCloud) SetMountOwnership(ctx context.Context, vm config.Config, mountPoint, owner string) error {
	return gcloud.SetMountOwnership(ctx, vm, mountPoint, owner)
}

func (realGCloud) Copy(ctx context.Context, vm config.Config, spec TransferSpec, out io.Writer) error {
	return gcloud.RunSCP(ctx, vm, spec, out)
}

func (realGCloud) HourlyRate(_ context.Context, cfg config.Config) float64 {
	types, err := gcloud.FetchMachineTypes(cfg.ProjectID, cfg.Zone)
	if err != nil {
		return 0
	}
	for _, mt := range types {
		if mt.Name == cfg.MachineType {
			return gcloud.CalculateHourlyRate(mt.Name, gcloud.MachineFamily(mt.Name), mt.GuestCpus,
				float64(mt.MemoryMB)/1024, gcloud.FetchComputeRates(cfg.Region))
		}
	}
	return 0
}

type realTerraform struct{}

func (realTerraform) InstalledPath() string { return terraform.InstalledPath() }

func (realTerraform) EnsureInstalled(ctx context.Context) (string, error) {
	return terraform.EnsureInstalled(ctx)
}

func (realTerraform) Open(dir, execPath string, out io.Writer) (Workspace, error) {
	r, err := terraform.NewRunner(dir, execPath)
	if err != nil {
		return nil, err
	}
	r.SetOutput(out, out)
	return r, nil
}
