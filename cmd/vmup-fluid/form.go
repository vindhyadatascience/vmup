//go:build !linux || desktop

package main

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"

	"github.com/vindhyadatascience/vmup/internal/desktop"
)

// lookupTime is how long reading what there is to choose from may take.
const lookupTime = 45 * time.Second

// vmForm is a VM being made or edited. The properties are what the user has
// chosen; the rest is what there is to choose from, nil until it is read.
type vmForm struct {
	edit  string // the VM's name, or empty for a new one
	ready bool
	saved desktop.VMConfig

	name, project, image, region, zone *fluidui.Property[string]
	machine, disk, ports, user, domain *fluidui.Property[string]
	problem                            *fluidui.Property[string]

	images   *desktop.Images
	zones    map[string][]string
	machines *desktop.MachineTypes
	arch     string // of the saved image
	asked    [2]string
	price    string // of the chosen machine type
}

func (s *screen) openForm(vm string) {
	f := &vmForm{edit: vm}
	for _, p := range []**fluidui.Property[string]{&f.name, &f.project, &f.image, &f.region, &f.zone, &f.machine, &f.disk, &f.ports, &f.user, &f.domain, &f.problem} {
		*p = fluidui.NewProperty("")
	}
	s.form = f
	s.go_(place{page: pageForm, vm: vm})
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), lookupTime)
		defer cancel()
		var cfg desktop.VMConfig
		var err error
		if vm == "" {
			cfg = s.svc.NewVMConfig(ctx)
		} else {
			cfg, err = s.svc.EditVMConfig(ctx, vm)
		}
		s.post(func() {
			if err != nil {
				f.problem.Set(sentence(err.Error()))
			}
			f.saved, f.ready = cfg, true
			f.name.Set(cfg.Name)
			f.project.Set(cfg.Project)
			f.region.Set(cfg.Region)
			f.zone.Set(cfg.Zone)
			f.machine.Set(cfg.MachineType)
			f.disk.Set(cfg.BootDiskGB)
			f.ports.Set(cfg.Ports)
			f.user.Set(cfg.Username)
			f.domain.Set(cfg.UserDomain)
			s.lookUp(f)
			s.render()
			if vm == "" && s.ui.FocusWidget("form-name") {
				// After the frame that puts the name into the field.
				time.AfterFunc(100*time.Millisecond, func() {
					s.post(func() { _ = s.ui.SetSelection("form-name", 0, len(cfg.Name)) })
				})
			}
		})
		if vm != "" {
			if arch, err := s.svc.ImageArch(ctx, cfg.ImageProject, cfg.Image); err == nil {
				s.post(func() { f.arch = arch; s.render() })
			}
			return
		}
		images := s.svc.Images(ctx)
		s.post(func() {
			f.images = &images
			if all := f.allImages(); len(all) > 0 {
				f.image.Set(imageKey(all[0]))
			}
			s.render()
		})
	}()
}

func (s *screen) closeForm() {
	vm := s.at.vm
	s.form = nil
	if vm == "" {
		s.go_(place{page: pageWelcome})
		return
	}
	s.go_(place{page: pageMachine, vm: vm})
}

// lookUp reads the zones of the project and the machine types of the zone, if
// either is another than the last time. It runs on the UI goroutine.
func (s *screen) lookUp(f *vmForm) {
	want := [2]string{strings.TrimSpace(f.project.Get()), strings.TrimSpace(f.zone.Get())}
	was := f.asked
	f.asked = want
	if want[0] == "" || want == was {
		return
	}
	look := func(fn func(context.Context) func()) {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), lookupTime)
			defer cancel()
			use := fn(ctx)
			s.post(func() {
				if f.asked == want {
					use()
					s.render()
				}
			})
		}()
	}
	if want[0] != was[0] && f.edit == "" {
		f.zones = nil
		look(func(ctx context.Context) func() {
			zones, err := s.svc.Zones(ctx, want[0])
			return func() {
				f.zones = zones
				if err != nil || zones == nil {
					f.zones = map[string][]string{} // to be typed
				}
			}
		})
	}
	f.machines = nil
	look(func(ctx context.Context) func() {
		m := s.svc.MachineTypes(ctx, want[0], want[1])
		return func() { f.machines = &m }
	})
}

func imageKey(i desktop.Image) string { return i.Project + "/" + i.Name }

func (f *vmForm) allImages() []desktop.Image {
	if f.images == nil {
		return nil
	}
	return append(slices.Clone(f.images.Own), f.images.Standard...)
}

func (f *vmForm) chosenImage() desktop.Image {
	for _, i := range f.allImages() {
		if imageKey(i) == f.image.Get() {
			return i
		}
	}
	return desktop.Image{Name: f.saved.Image, Project: f.saved.ImageProject, Arch: f.arch}
}

func (f *vmForm) config() desktop.VMConfig {
	c := f.saved
	c.Name, c.Project, c.Region, c.Zone = f.name.Get(), f.project.Get(), f.region.Get(), f.zone.Get()
	c.MachineType, c.BootDiskGB, c.Ports, c.Username, c.UserDomain = f.machine.Get(), f.disk.Get(), f.ports.Get(), f.user.Get(), f.domain.Get()
	image := f.chosenImage()
	c.Image, c.ImageProject = image.Name, image.Project
	return c
}

type formInputs struct {
	form            *vmForm
	ready           bool
	image           string
	images, zones   int
	machines        int
	region, arch    string
	machine         string
	dark, compact   bool
	noImages, typed bool
}

func (s *screen) renderForm() {
	f := s.form
	if f == nil {
		s.at = place{page: pageWelcome}
		s.settle()
		s.render()
		return
	}
	in := formInputs{form: f, ready: f.ready, machine: f.machine.Get(), image: f.image.Get(), images: len(f.allImages()), zones: len(f.zones), region: f.region.Get(),
		arch: f.chosenImage().Arch, dark: s.palette().dark, compact: s.compact(), noImages: f.images == nil, typed: f.zones != nil && len(f.zones) == 0}
	if f.machines != nil {
		in.machines = 1 + len(f.machines.Types)
	}
	s.region("page", in, func() el { return s.formPage(f) })
}

func usd(n float64) string {
	if n < 0.1 {
		return fmt.Sprintf("$%.3f", n)
	}
	return fmt.Sprintf("$%.2f", n)
}

func describeMachine(t desktop.MachineType) string {
	d := fmt.Sprintf("%d vCPU, %g GB", t.CPUs, float64(int(t.MemoryGB*10))/10)
	if t.HourlyUSD > 0 {
		d += ", about " + usd(t.HourlyUSD) + " an hour"
	}
	return d
}

func (s *screen) formPage(f *vmForm) el {
	if !f.ready {
		return fluidui.FlexColumn(fluidui.NewSpinner().ID("form-spinner").Size(24, 24)).Center().Fill()
	}
	input := func(p *fluidui.Property[string]) el { return fluidui.Input().BindValue(p) }
	changed := func(string) { s.post(func() { s.lookUp(f); s.render() }) }
	group := func(id, title string, rows ...el) el {
		return fluidui.FlexColumn(
			fluidui.Text(title).ID(id+"-title").FontSize(textBody).Weight(600),
			fluidui.FlexColumn(whole(rows)...).ID(id+"-card").Gap(space4).Padding(space4).Fluid().
				Background(fluidui.Paint{Theme: fluidui.ColorCard}).Border(1, fluidui.Paint{Theme: fluidui.ColorBorder}).Radius(radiusCard),
		).ID(id).Gap(space2).Fluid()
	}

	machine := s.machineField(f)
	size := s.pair("form-size", machine, field("form-disk", "Boot disk (GB)", "For the system. It is deleted along with the VM.", input(f.disk)))
	access := group("form-access", "Access",
		field("form-ports", "Ports", "Tunnels to open, as local:remote. For more than one, 8787:8787,8888:8888.", input(f.ports)),
		s.pair("form-account",
			field("form-user", "Username", "The part of your Google account before the @.", input(f.user)),
			field("form-domain", "Email domain", "The part after the @. This account is given access.", input(f.domain))),
	)
	problem := s.problemText("form-problem", f.problem)
	if f.edit != "" {
		fixed := section("form-fixed", "Image and place", el{},
			fact("form-fixed-image", "Image", text("form-fixed-image-value", f.saved.Image+" ("+f.saved.ImageProject+")").Truncate()),
			fact("form-fixed-zone", "Zone", text("form-fixed-zone-value", f.saved.Zone).Truncate()),
			fact("form-fixed-project", "Project", text("form-fixed-project-value", f.saved.Project).Truncate()),
		)
		return scrollRegion("page", formWidth, problem, group("form-machine", "Machine", size), access, fixed,
			small("form-fixed-why", "These cannot change: that would need a new VM."))
	}

	basics := group("form-basics", "Name and place",
		s.pair("form-names",
			field("form-name", "Name", "Lowercase letters, digits and hyphens.", input(f.name)),
			field("form-project", "Project ID", "The Google Cloud project to create it in.", input(f.project).OnCommit(changed))),
		s.placeFields(f, changed),
	)
	return scrollRegion("page", formWidth, problem, basics, group("form-machine", "Machine", s.imageField(f), size), access)
}

func (s *screen) placeFields(f *vmForm, changed func(string)) el {
	if len(f.zones) == 0 {
		hint := "Reading the regions…"
		if f.zones != nil {
			hint = "The zones of this project could not be read, so type one."
		}
		return s.pair("form-place",
			field("form-region", "Region", hint, fluidui.Input().BindValue(f.region)),
			field("form-zone", "Zone", "", fluidui.Input().BindValue(f.zone).OnCommit(changed)))
	}
	regions := options(slices.Sorted(maps.Keys(f.zones)), f.region.Get())
	return s.pair("form-place",
		field("form-region", "Region", "", fluidui.Select().Options(regions).BindValue(f.region).OnChange(func(r string) {
			zones, old := f.zones[r], f.zone.Get()
			// Stay in the zone of the same letter if there is one.
			if same := r + old[max(0, strings.LastIndex(old, "-")):]; slices.Contains(zones, same) {
				f.zone.Set(same)
			} else if len(zones) > 0 {
				f.zone.Set(zones[0])
			}
			changed(r)
		})),
		field("form-zone", "Zone", "", fluidui.Select().Options(options(f.zones[f.region.Get()], f.zone.Get())).BindValue(f.zone).OnChange(changed)))
}

// options are values to choose from, with current even if it is not among them.
func options(values []string, current string) []fluidui.SelectOption {
	if current != "" && !slices.Contains(values, current) {
		values = append([]string{current}, values...)
	}
	var out []fluidui.SelectOption
	for _, v := range values {
		out = append(out, fluidui.SelectOption{Value: v, Label: v})
	}
	return out
}

func (s *screen) imageField(f *vmForm) el {
	if f.images == nil {
		return field("form-image", "Image", "", fluidui.Select().Placeholder("Reading the images…").Disabled())
	}
	var out []fluidui.SelectOption
	for _, i := range f.allImages() {
		name := i.Name
		if i.Family != "" && i.Family != i.Name {
			name += " (" + i.Family + ")"
		}
		out = append(out, fluidui.SelectOption{Value: imageKey(i), Label: name, Group: i.Project})
	}
	return field("form-image", "Image", f.images.Notice, fluidui.Select().Options(out).BindValue(f.image).OnChange(func(string) { s.post(s.render) }))
}

func (s *screen) machineField(f *vmForm) el {
	if f.machines == nil {
		return field("form-type", "Type", "", fluidui.Select().Placeholder("Reading the machine types…").Disabled())
	}
	arch := f.chosenImage().Arch
	var out []fluidui.SelectOption
	prices := map[string]string{}
	fits := false
	for _, t := range f.machines.Types {
		if arch != "" && t.Arch != "" && t.Arch != arch {
			continue
		}
		group := "All others"
		if t.Common {
			group = "Recommended"
		}
		fits = fits || t.Name == f.machine.Get()
		prices[t.Name] = describeMachine(t)
		out = append(out, fluidui.SelectOption{Value: t.Name, Label: t.Name, Group: group})
	}
	switch {
	case fits:
	case f.edit != "" && !slices.ContainsFunc(f.machines.Types, func(t desktop.MachineType) bool { return t.Name == f.machine.Get() }):
		out = append([]fluidui.SelectOption{{Value: f.machine.Get(), Label: f.machine.Get() + " (current)"}}, out...)
	case len(out) > 0:
		f.machine.Set(out[0].Value)
	}
	f.price = prices[f.machine.Get()]
	return field("form-type", "Type", f.price, fluidui.Select().Options(out).BindValue(f.machine).OnChange(func(string) { s.post(s.render) }))
}

// reviewForm says what creating or changing the VM would do, and asks.
func (s *screen) reviewForm() {
	f := s.form
	if f == nil || !f.ready {
		return
	}
	f.problem.Set("")
	cfg := f.config()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), lookupTime)
		defer cancel()
		plan, err := s.svc.PlanVM(ctx, cfg, f.edit == "")
		s.post(func() {
			switch {
			case s.form != f:
			case err != nil:
				f.problem.Set(sentence(err.Error()))
				_ = s.ui.ScrollTo("page-scroll", 0, 0)
			default:
				s.showPlan(f, plan)
			}
		})
	}()
}

func (s *screen) showPlan(f *vmForm, plan desktop.VMPlan) {
	cfg, p := plan.Config, s.palette()
	problem := fluidui.NewProperty("")
	var rows, children []el
	line := func(id, name, value string) {
		rows = append(rows, fact("plan-"+id, name, text("plan-"+id+"-value", value).Truncate()))
	}
	title, verb, variant := "Create "+cfg.Name+"?", "Create VM", fluidui.Default
	if plan.Create {
		line("type", "Type", cfg.MachineType)
		line("disk", "Boot disk", cfg.BootDiskGB+" GB")
		line("image", "Image", cfg.Image)
		line("zone", "Zone", cfg.Zone)
		line("project", "Project", cfg.Project)
		ports := cfg.Ports
		if ports == "" {
			ports = "none"
		}
		line("ports", "Ports", ports)
	} else {
		title, verb = "Update "+cfg.Name+"?", "Update VM"
		if plan.Replaces {
			verb, variant = "Update, maybe recreate", fluidui.Destructive
			children = append(children, s.note("plan-replaces", lucide.TriangleAlert, p.bad, p.badWash,
				"This may destroy the VM and create it anew, and lose everything on its boot disk. Copy what you need first. Data disks are kept."))
		}
		for i, c := range plan.Changes {
			from, to := c.From, c.To
			if from == "" {
				from = "none"
			}
			if to == "" {
				to = "none"
			}
			line(fmt.Sprint("change-", i), c.Field, from+" → "+to)
		}
		if len(rows) == 0 {
			line("same", "Changes", "None. Updating repairs what is missing.")
		}
	}
	children = append(children, fluidui.FlexColumn(withRules("plan", rows)...).ID("plan-rows").Fluid().
		Border(1, fluidui.Paint{Theme: fluidui.ColorBorder}).Radius(radiusCard).ClipContent())
	cost := "There is no price estimate for this machine type."
	if plan.HourlyUSD > 0 {
		cost = "About " + usd(plan.HourlyUSD) + " an hour while it runs. Disks and network traffic come on top."
	}
	if !plan.Create {
		cost += " The VM may restart, and its tunnels close meanwhile."
	}
	children = append(children, small("plan-cost", cost), s.problemText("plan-problem", problem),
		s.footer(button("plan-ok", verb, 0, variant, func() {
			s.submit(problem, func() error { _, err := s.svc.ApplyVM(plan); return err }, func() {
				s.closeDialog()
				s.form = nil
				to := place{page: pageMachine, vm: cfg.Name}
				if plan.Create {
					to = place{page: pageActivity} // the VM is not in the list until it is made
				}
				s.op[""] = 0
				s.go_(to)
			})
		})))
	s.openDialog(title, "", 460, children...)
}

// withRules puts a hairline between rows.
func withRules(id string, rows []el) []el {
	var out []el
	for i, r := range rows {
		if i > 0 {
			out = append(out, rule(fmt.Sprint(id, "-rule-", i)))
		}
		out = append(out, r)
	}
	return out
}
