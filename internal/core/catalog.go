package core

import (
	"context"

	"github.com/vindhyadatascience/vmup/internal/gcloud"
	"github.com/vindhyadatascience/vmup/internal/platform"
)

// The things a VM is made of, as Google Cloud describes them.
type (
	MachineType = gcloud.MachineTypeInfo
	Image       = gcloud.ImageInfo
	// Rates holds compute prices by machine family; see HourlyUSD.
	Rates = map[string]gcloud.MachineTypeRate
)

// Catalog lists what a new VM or disk can be made from. Core offers it through
// Core.GCloud. Nothing in it changes anything.
type Catalog interface {
	// Project is gcloud's current project, or "".
	Project(ctx context.Context) string
	// Account is the user's name and email domain, from gcloud's current
	// account. Both are empty if there is none.
	Account(ctx context.Context) (username, domain string)

	// Zones returns the zones of every region a project can use.
	Zones(ctx context.Context, projectID string) (map[string][]string, error)
	MachineTypes(ctx context.Context, projectID, zone string) ([]MachineType, error)
	Rates(ctx context.Context, region string) Rates

	// Images returns a project's own images; if the project cannot be read,
	// IsAccessDenied is true of the error.
	Images(ctx context.Context, projectID string) ([]Image, error)
	// StandardImages returns the images Google and its partners publish.
	StandardImages(ctx context.Context) ([]Image, error)
	// ImageArch returns an image's architecture, e.g. "X86_64".
	ImageArch(ctx context.Context, projectID, image string) (string, error)
}

// IsAccessDenied reports whether err means the project does not exist or the
// user may not read it.
func IsAccessDenied(err error) bool { return gcloud.IsAccessDenied(err) }

// CommonMachineTypes are general-purpose machine types to recommend, or to offer
// if a zone's own cannot be listed.
var CommonMachineTypes = []MachineType{
	{Name: "e2-highmem-2", GuestCpus: 2, MemoryMB: 16 * 1024},
	{Name: "e2-highmem-4", GuestCpus: 4, MemoryMB: 32 * 1024},
	{Name: "e2-highmem-8", GuestCpus: 8, MemoryMB: 64 * 1024},
	{Name: "e2-standard-2", GuestCpus: 2, MemoryMB: 8 * 1024},
	{Name: "e2-standard-4", GuestCpus: 4, MemoryMB: 16 * 1024},
}

// HourlyUSD estimates what a machine type costs per hour, or 0 if unknown.
func HourlyUSD(machineType string, vcpus int, memoryGB float64, rates Rates) float64 {
	return gcloud.CalculateHourlyRate(machineType, gcloud.MachineFamily(machineType), vcpus, memoryGB, rates)
}

type realCatalog struct{}

func (realCatalog) Project(context.Context) string           { return platform.DetectGCPProject() }
func (realCatalog) Account(context.Context) (string, string) { return platform.DetectUserAccount() }

func (realCatalog) Zones(_ context.Context, projectID string) (map[string][]string, error) {
	return gcloud.FetchZonesByRegion(projectID)
}

func (realCatalog) MachineTypes(_ context.Context, projectID, zone string) ([]MachineType, error) {
	return gcloud.FetchMachineTypes(projectID, zone)
}

func (realCatalog) Rates(_ context.Context, region string) Rates {
	return gcloud.FetchComputeRates(region)
}

func (realCatalog) Images(_ context.Context, projectID string) ([]Image, error) {
	return gcloud.FetchImages(projectID)
}

func (realCatalog) StandardImages(context.Context) ([]Image, error) {
	return gcloud.FetchStandardImages()
}

func (realCatalog) ImageArch(_ context.Context, projectID, image string) (string, error) {
	return gcloud.FetchImageArch(projectID, image)
}
