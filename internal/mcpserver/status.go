package mcpserver

import (
	"context"
	"errors"
	"sort"
	"strings"

	"github.com/vindhyadatascience/vmup/internal/config"
	"github.com/vindhyadatascience/vmup/internal/core"
)

type doctorJSON struct {
	OK              bool   `json:"ok"`
	Problem         string `json:"problem,omitempty"`
	RunThis         string `json:"user_should_run,omitempty"`
	GCloudInstalled bool   `json:"gcloud_installed"`
	LoggedIn        bool   `json:"logged_in"`
	ADC             bool   `json:"application_default_credentials"`
	Terraform       string `json:"terraform"`
}

func (c *call) doctor(ctx context.Context) (doctorJSON, error) {
	r, err := c.Preflight(ctx)
	if err != nil {
		return doctorJSON{}, err
	}
	out := doctorJSON{OK: r.Err() == nil, Problem: errText(r.Err()), GCloudInstalled: r.GCloudInstalled,
		LoggedIn: r.LoggedIn, ADC: r.ADC, Terraform: r.TerraformPath}
	if out.Terraform == "" {
		out.Terraform = "not installed yet; vmup installs it when it is first needed"
	}
	var auth *core.AuthError
	if errors.As(r.Err(), &auth) {
		out.RunThis = auth.Command()
	}
	return out, nil
}

func (s *Server) addStatusTools() {
	add(s, tool("doctor", "Check prerequisites",
		"Check that the gcloud CLI is installed and logged in and terraform is available, and say how to fix what is not.", reads),
		func(ctx context.Context, c *call, _ noInput) (any, error) { return c.doctor(ctx) })

	add(s, tool("status", "Overview",
		"Everything at a glance: whether vmup is ready to use, and all VMs, tunnels and data disks. Start here.", reads),
		func(ctx context.Context, c *call, _ noInput) (any, error) {
			ready, err := c.doctor(ctx)
			if err != nil {
				return nil, err
			}
			vms, err := c.ListVMs(ctx)
			if err != nil {
				return nil, err
			}
			disks, err := c.ListDisks(ctx)
			if err != nil {
				return nil, err
			}
			out := struct {
				Ready   doctorJSON `json:"ready"`
				DataDir string     `json:"data_dir"`
				Running int        `json:"vms_running"`
				VMs     []vmJSON   `json:"vms"`
				Disks   []diskJSON `json:"disks"`
			}{Ready: ready, DataDir: config.DataDir(), VMs: []vmJSON{}, Disks: []diskJSON{}}
			for _, vm := range vms {
				if vm.Status == "RUNNING" {
					out.Running++
				}
				out.VMs = append(out.VMs, vmOf(vm))
			}
			for _, d := range disks {
				out.Disks = append(out.Disks, diskOf(d))
			}
			return out, nil
		})
}

func (s *Server) addCatalogTools() {
	type zoneInput struct {
		ProjectID string `json:"project_id,omitempty" jsonschema:"default: gcloud's current project"`
	}
	add(s, tool("zone_list", "List zones", "List the regions and zones a VM can be created in.", reads),
		func(ctx context.Context, c *call, in zoneInput) (any, error) {
			project, err := c.projectOr(ctx, in.ProjectID)
			if err != nil {
				return nil, err
			}
			zones, err := c.GCloud.Zones(ctx, project)
			if err != nil {
				return nil, err
			}
			return map[string]any{"zones_by_region": zones}, nil
		})

	type machineInput struct {
		Zone      string `json:"zone" jsonschema:"for example us-central1-a"`
		ProjectID string `json:"project_id,omitempty" jsonschema:"default: gcloud's current project"`
		Filter    string `json:"filter,omitempty" jsonschema:"only names containing this, for example e2- or highmem"`
	}
	add(s, tool("machine_type_list", "List machine types",
		"List the machine types of a zone with vCPUs, memory and estimated price per hour. A VM's machine type and image need the same architecture.", reads),
		func(ctx context.Context, c *call, in machineInput) (any, error) {
			project, err := c.projectOr(ctx, in.ProjectID)
			if err != nil {
				return nil, err
			}
			types, err := c.GCloud.MachineTypes(ctx, project, in.Zone)
			if err != nil {
				return nil, err
			}
			region := in.Zone
			if i := strings.LastIndex(region, "-"); i > 0 {
				region = region[:i]
			}
			rates := c.GCloud.Rates(ctx, region)
			type machine struct {
				Name         string  `json:"name"`
				VCPUs        int     `json:"vcpus"`
				MemoryGB     float64 `json:"memory_gb"`
				Architecture string  `json:"architecture"`
				HourlyUSD    float64 `json:"estimated_hourly_usd,omitempty"`
			}
			out := []machine{}
			for _, t := range types {
				if strings.Contains(t.Name, in.Filter) {
					gb := float64(t.MemoryMB) / 1024
					out = append(out, machine{t.Name, t.GuestCpus, gb, t.Arch(), core.HourlyUSD(t.Name, t.GuestCpus, gb, rates)})
				}
			}
			sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
			return map[string]any{"machine_types": out}, nil
		})

	type imageInput struct {
		Project string `json:"project,omitempty" jsonschema:"list this project's own images; default: the image project in vmup's settings, if the user can read it, and the public images"`
		Filter  string `json:"filter,omitempty" jsonschema:"only images whose name, family or project contains this, for example debian"`
	}
	add(s, tool("image_list", "List images", "List the images a VM can boot from.", reads),
		func(ctx context.Context, c *call, in imageInput) (any, error) {
			var images []core.Image
			if in.Project != "" {
				var err error
				if images, err = c.GCloud.Images(ctx, in.Project); err != nil {
					return nil, err
				}
			} else {
				if p := config.LoadSettings().EffectiveImageProject(); p != "" {
					own, err := c.GCloud.Images(ctx, p)
					// The default image project is not open to everybody.
					if err != nil && !core.IsAccessDenied(err) {
						return nil, err
					}
					images = own
				}
				standard, err := c.GCloud.StandardImages(ctx)
				if err != nil {
					return nil, err
				}
				images = append(images, standard...)
			}
			type image struct {
				Name         string `json:"image"`
				Project      string `json:"image_project"`
				Family       string `json:"family,omitempty"`
				Architecture string `json:"architecture,omitempty"`
			}
			out := []image{}
			seen := map[string]bool{}
			for _, i := range images {
				key := i.Project + "/" + i.Name
				if seen[key] || !strings.Contains(key+"/"+i.Family, in.Filter) {
					continue
				}
				seen[key] = true
				out = append(out, image{i.Name, i.Project, i.Family, i.Architecture})
			}
			return map[string]any{"images": out}, nil
		})
}

func (c *call) projectOr(ctx context.Context, project string) (string, error) {
	if project == "" {
		project = c.GCloud.Project(ctx)
	}
	if project == "" {
		return "", &core.InvalidConfigError{Field: "project ID", Reason: "none given, and gcloud has no current project"}
	}
	return project, nil
}
