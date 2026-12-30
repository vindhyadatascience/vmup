//go:build !linux || desktop

package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"

	"github.com/vindhyadatascience/vmup/internal/core"
	"github.com/vindhyadatascience/vmup/internal/desktop"
)

// lookupTime is how long reading what there is to choose from may take.
const lookupTime = 45 * time.Second

// vmForm is a VM being made or edited. The properties are what the user has
// chosen; the rest is what there is to choose from, nil until it is read.
type vmForm struct {
	edit   string // the VM's name, or empty for a new one
	ready  bool
	broken string // why the VM cannot be edited
	saved  desktop.VMConfig

	name, project, image, region, zone *fluidui.Property[string]
	machine, disk, user, domain        *fluidui.Property[string]
	imageProject, imageName            *fluidui.Property[string] // typed, if there are no images to choose from
	problem                            *fluidui.Property[string] // what is not about one field
	problems                           map[string]*fluidui.Property[string]
	ports                              []*portRow
	lastPort                           int // the ID of the newest row

	images       *desktop.Images
	zones        map[string][]string
	zonesProblem string
	machines     *desktop.MachineTypes
	arch         *string // of the saved image
	asked        [2]string
	typing       *time.Timer // until what was typed is looked up
	checking     bool        // for the review
}

// formProblems are the fields that can say what is wrong with them, from the top,
// and what core calls their values.
var formProblems = []struct{ field, core string }{
	{"form-name", "VM name"}, {"form-project", "project ID"}, {"form-region", "region"}, {"form-zone", "zone"},
	{"form-image-project", "image project"}, {"form-image", "image"}, {"form-type", "machine type"}, {"form-disk", "boot disk size"},
	{"form-user", "username"}, {"form-domain", "user domain"}, {"form-ports", "ports"},
}

func newVMForm(vm string) *vmForm {
	f := &vmForm{edit: vm, problems: map[string]*fluidui.Property[string]{}}
	for _, p := range []**fluidui.Property[string]{&f.name, &f.project, &f.image, &f.region, &f.zone, &f.machine, &f.disk, &f.user, &f.domain,
		&f.imageProject, &f.imageName, &f.problem} {
		*p = fluidui.NewProperty("")
	}
	for _, p := range formProblems {
		f.problems[p.field] = fluidui.NewProperty("")
	}
	return f
}

// fill puts a configuration into the fields.
func (f *vmForm) fill(cfg desktop.VMConfig) {
	f.saved, f.ready = cfg, true
	f.name.Set(cfg.Name)
	f.project.Set(cfg.Project)
	f.region.Set(cfg.Region)
	f.zone.Set(cfg.Zone)
	f.machine.Set(cfg.MachineType)
	f.disk.Set(cfg.BootDiskGB)
	f.user.Set(cfg.Username)
	f.domain.Set(cfg.UserDomain)
	f.imageProject.Set(cfg.ImageProject)
	f.imageName.Set(cfg.Image)
	f.setPorts(cfg.Ports, cfg.PortLabels)
}

func (s *screen) openForm(vm string) {
	f := newVMForm(vm)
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
				f.broken = sentence(err.Error())
				s.render()
				return
			}
			f.fill(cfg)
			s.lookUp(f)
			s.render()
			if vm == "" && s.form == f && s.ui.FocusWidget("form-name") {
				// After the frame that puts the name into the field.
				time.AfterFunc(100*time.Millisecond, func() {
					s.post(func() { _ = s.ui.SetSelection("form-name", 0, len(cfg.Name)) })
				})
			}
		})
		if err != nil {
			return
		}
		if vm != "" {
			arch, err := s.svc.ImageArch(ctx, cfg.ImageProject, cfg.Image)
			if err != nil {
				arch = "" // offer all machine types
			}
			s.post(func() { f.arch = &arch; s.render() })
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

// typed looks up what depends on a field, once the user has stopped typing in it
// for a moment. The form cannot be reviewed until then.
func (s *screen) typed(f *vmForm) {
	if f.typing != nil {
		f.typing.Stop()
	}
	var timer *time.Timer
	timer = time.AfterFunc(500*time.Millisecond, func() {
		s.post(func() {
			if f.typing == timer {
				f.typing = nil
				s.lookUp(f)
				s.render()
			}
		})
	})
	f.typing = timer
	s.post(s.render)
}

// lookUp reads the zones of the project and the machine types of the zone, if
// either is another than the last time. It runs on the UI goroutine.
func (s *screen) lookUp(f *vmForm) {
	want := [2]string{strings.TrimSpace(f.project.Get()), strings.TrimSpace(f.zone.Get())}
	was := f.asked
	f.asked = want
	if want == was && f.machines != nil {
		return
	}
	look := func(still func() bool, fn func(context.Context) func()) {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), lookupTime)
			defer cancel()
			use := fn(ctx)
			s.post(func() {
				if still() {
					use()
					s.render()
				}
			})
		}()
	}
	if f.edit == "" && (want[0] != was[0] || f.zones == nil) {
		f.zones, f.zonesProblem = nil, ""
		if want[0] == "" {
			f.zones = map[string][]string{}
		} else {
			look(func() bool { return f.asked[0] == want[0] }, func(ctx context.Context) func() {
				zones, err := s.svc.Zones(ctx, want[0])
				return func() {
					f.zones = zones
					if err != nil {
						f.zonesProblem = err.Error()
					}
					if len(zones) == 0 {
						f.zones = map[string][]string{} // to be typed
					}
				}
			})
		}
	}
	f.machines = nil
	if want[0] == "" || want[1] == "" {
		f.machines = &desktop.MachineTypes{} // the review says what is missing
		return
	}
	look(func() bool { return f.asked == want }, func(ctx context.Context) func() {
		m := s.svc.MachineTypes(ctx, want[0], want[1])
		return func() { f.machines = &m }
	})
}

// waiting is why the form cannot be reviewed yet, or empty.
func (f *vmForm) waiting() string {
	switch {
	case f.broken != "":
		return ""
	case f.checking:
		return "Checking…"
	case !f.ready, f.typing != nil, f.machines == nil, f.edit == "" && f.images == nil, f.edit != "" && f.arch == nil:
		return "Reading what there is to choose from…"
	}
	return ""
}

func imageKey(i desktop.Image) string { return i.Project + "/" + i.Name }

func (f *vmForm) allImages() []desktop.Image {
	if f.images == nil {
		return nil
	}
	return append(slices.Clone(f.images.Own), f.images.Standard...)
}

func (f *vmForm) chosenImage() desktop.Image {
	if f.edit != "" {
		image := desktop.Image{Name: f.saved.Image, Project: f.saved.ImageProject}
		if f.arch != nil {
			image.Arch = *f.arch
		}
		return image
	}
	for _, i := range f.allImages() {
		if imageKey(i) == f.image.Get() {
			return i
		}
	}
	return desktop.Image{Name: f.imageName.Get(), Project: f.imageProject.Get()}
}

func (f *vmForm) config() desktop.VMConfig {
	c := f.saved
	c.Name, c.Project, c.Region, c.Zone = f.name.Get(), f.project.Get(), f.region.Get(), f.zone.Get()
	c.MachineType, c.BootDiskGB, c.Username, c.UserDomain = f.machine.Get(), f.disk.Get(), f.user.Get(), f.domain.Get()
	c.Ports, c.PortLabels = f.portConfig()
	image := f.chosenImage()
	c.Image, c.ImageProject = image.Name, image.Project
	return c
}

// check puts what is missing or cannot be right at the fields, all of it at once,
// and returns the first of them, or "". Core checks the rest.
func (f *vmForm) check() string {
	f.problem.Set("")
	c := f.config()
	empty := func(v string) bool { return strings.TrimSpace(v) == "" }
	wrong := map[string]string{}
	for _, v := range []struct{ field, value, say string }{
		{"form-name", c.Name, "Give the VM a name."},
		{"form-project", c.Project, "Enter the ID of a project."},
		{"form-region", c.Region, "Choose a region."},
		{"form-zone", c.Zone, "Choose a zone."},
		{"form-image-project", c.ImageProject, "Enter the project that has the image."},
		{"form-image", c.Image, "Enter the name of an image."},
		{"form-type", c.MachineType, "Choose a machine type."},
		{"form-user", c.Username, "Enter a username."},
	} {
		if empty(v.value) {
			wrong[v.field] = v.say
		}
	}
	if zone, region := strings.TrimSpace(c.Zone), strings.TrimSpace(c.Region); f.edit == "" && zone != "" && region != "" && !strings.HasPrefix(zone, region+"-") {
		wrong["form-zone"] = "This zone is not in the region " + region + "."
	}
	if n, err := strconv.Atoi(strings.TrimSpace(c.BootDiskGB)); err != nil || n < 10 {
		wrong["form-disk"] = "Use a whole number, at least 10."
	}
	first := ""
	for _, p := range formProblems {
		f.problems[p.field].Set(wrong[p.field])
		if first == "" && wrong[p.field] != "" {
			first = p.field
		}
	}
	if port := f.checkPorts(); first == "" {
		first = port
	}
	return first
}

// refuse shows why core did not take the form, and returns the field it is about,
// if there is one.
func (f *vmForm) refuse(err error) string {
	var invalid *core.InvalidConfigError
	if errors.As(err, &invalid) {
		for _, p := range formProblems {
			// The fields of a VM that exists show less.
			if p.core == invalid.Field && (f.edit == "" || !slices.Contains([]string{"form-name", "form-project", "form-region", "form-zone", "form-image-project", "form-image"}, p.field)) {
				f.problems[p.field].Set(sentence(invalid.Reason) + ".")
				return p.field
			}
		}
	}
	f.problem.Set(sentence(err.Error()))
	return ""
}

// showProblem brings a field that something is wrong with into sight, or the top
// of the form, where the rest is said.
func (s *screen) showProblem(field string) {
	s.render() // the edges of the fields
	if field == "" {
		s.say(true, s.form.problem.Get())
		_ = s.ui.ScrollTo("page-scroll", 0, 0)
		return
	}
	s.ui.FocusWidget(field)
	_ = s.ui.SetSelection(field, 0, math.MaxInt32) // to type over; not for a select
	says := field + "-problem"
	if _, ok := s.ui.Lookup(says); !ok { // a port has one for its row
		says = field[:strings.LastIndex(field, "-")] + "-problem"
	}
	s.ui.Reveal(says)
}

type formInputs struct {
	form                  *vmForm
	ready                 bool
	broken                string
	image                 string
	images, zones         int
	zonesProblem          string
	machines              *desktop.MachineTypes
	project, region, arch string
	machine               string
	ports, wrong          string
	dark, compact         bool
	wide                  bool
	noImages, noZones     bool
}

func (s *screen) renderForm() {
	f := s.form
	if f == nil {
		s.at = place{page: pageWelcome}
		s.settle()
		s.render()
		return
	}
	f.settleMachine()
	in := formInputs{form: f, ready: f.ready, broken: f.broken, image: f.image.Get(), images: len(f.allImages()), zones: len(f.zones), zonesProblem: f.zonesProblem,
		machines: f.machines, project: f.asked[0], region: f.region.Get(), arch: f.chosenImage().Arch, machine: f.machine.Get(),
		dark: s.palette().dark, compact: s.compact(), wide: s.wide(), noImages: f.images == nil, noZones: f.zones == nil}
	for _, r := range f.ports {
		in.ports += fmt.Sprint(r.id, " ")
		in.wrong += fmt.Sprint(r.localWrong, r.remoteWrong, r.labelWrong, s.alsoUses(f, r), " ")
	}
	for _, p := range formProblems {
		in.wrong += fmt.Sprint(f.problems[p.field].Get() != "", " ")
	}
	in.ports += f.offered()
	s.region("page", in, func() el { return s.formPage(f) })
}

func usd(n float64) string {
	if n < 0.1 {
		return fmt.Sprintf("$%.3f", n)
	}
	return fmt.Sprintf("$%.2f", n)
}

func memory(t desktop.MachineType) string {
	return strconv.FormatFloat(math.Round(t.MemoryGB*10)/10, 'f', -1, 64)
}

func describeMachine(t desktop.MachineType) string {
	d := fmt.Sprintf("%d vCPU, %s GB", t.CPUs, memory(t))
	if t.HourlyUSD > 0 {
		d += ", about " + usd(t.HourlyUSD) + " an hour"
	}
	return d
}

// vmField is field for one that can say what is wrong with it, in place of its hint
// and until its value changes.
func (s *screen) vmField(f *vmForm, id, label, hint string, control el) el {
	return s.noteField(f.problems[id], id, label, hint, control)
}

// noteField is a field that shows problem, if that is not empty, in place of its hint.
func (s *screen) noteField(problem *fluidui.Property[string], id, label, hint string, control el) el {
	e := field(id, label, "", control.Invalid(problem.Get() != ""))
	var notes []el
	if hint != "" {
		notes = append(notes, small(id+"-hint", hint).Fluid().BindVisible(fluidui.Computed(problem, func(t string) bool { return t == "" })))
	}
	notes = append(notes, s.fieldProblem(id+"-problem", problem))
	return e.WithChildren(notes...)
}

func (s *screen) fieldProblem(id string, problem *fluidui.Property[string]) el {
	return s.problemText(id, problem).FontSize(textSmall)
}

// mend forgets what was wrong with a field, as its value changes.
func (s *screen) mend(problems ...*fluidui.Property[string]) {
	for _, p := range problems {
		if p.Get() != "" {
			p.Set("")
			s.post(s.render)
		}
	}
}

// vmInput is a text field for p in the form. then is called as it changes.
func (s *screen) vmInput(f *vmForm, id string, p *fluidui.Property[string], then ...func()) el {
	return fluidui.Input().BindValue(p).OnChange(func(string) {
		s.mend(f.problems[id])
		for _, fn := range then {
			fn()
		}
	})
}

func (s *screen) formPage(f *vmForm) el {
	switch {
	case f.broken != "":
		return empty("form-broken", lucide.TriangleAlert, "This VM cannot be edited", f.broken,
			button("form-back", "Back", 0, fluidui.Outline, s.closeForm))
	case !f.ready:
		return fluidui.FlexColumn(fluidui.NewSpinner().ID("form-spinner").Size(24, 24)).Center().Fill()
	}
	group := func(id, title string, rows ...el) el { return formCard(id, title, space4, rows...) }

	diskHint := "For the system. It is deleted along with the VM."
	if f.edit != "" {
		diskHint = "It grows in place. A smaller size means destroying the VM and making it anew."
	}
	size := s.vmField(f, "form-disk", "Boot disk (GB)", diskHint, s.vmInput(f, "form-disk", f.disk))
	if !s.compact() {
		size = s.pair("form-size", size, fluidui.FlexRow().ID("form-size-rest"))
	}
	ports := group("form-ports-group", "Ports", s.portFields(f)...)
	access := group("form-access", "Access",
		s.pair("form-account",
			s.vmField(f, "form-user", "Username", "The part of your Google account before the @.", s.vmInput(f, "form-user", f.user)),
			s.vmField(f, "form-domain", "Email domain", "The part after the @. This account is given access.", s.vmInput(f, "form-domain", f.domain))),
	)
	problem := s.formProblem(f)
	if f.edit != "" {
		fixed := section("form-fixed", "Image and place", el{},
			fact("form-fixed-image", "Image", text("form-fixed-image-value", f.saved.Image+" ("+f.saved.ImageProject+")").Truncate()),
			fact("form-fixed-zone", "Zone", text("form-fixed-zone-value", f.saved.Zone).Truncate()),
			fact("form-fixed-project", "Project", text("form-fixed-project-value", f.saved.Project).Truncate()),
		)
		return scrollRegion("page", s.formColumns(), append([]el{problem}, s.twoColumns("form-columns",
			[]el{group("form-machine", "Machine", s.machineField(f), size), ports},
			[]el{access, fixed, small("form-fixed-why", "The image and the place cannot change: that would need a new VM.")})...)...)
	}

	basics := group("form-basics", "Name and place",
		s.pair("form-names",
			s.vmField(f, "form-name", "Name", "Lowercase letters, digits and hyphens.", s.vmInput(f, "form-name", f.name)),
			s.vmField(f, "form-project", "Project ID", "The Google Cloud project to create it in.", s.vmInput(f, "form-project", f.project, func() { s.typed(f) }))),
		s.placeFields(f),
	)
	return scrollRegion("page", s.formColumns(), append([]el{problem}, s.twoColumns("form-columns",
		[]el{basics, group("form-machine", "Machine", append(s.imageFields(f), s.machineField(f), size)...)}, []el{ports, access})...)...)
}

// formProblem is what is wrong with the form as a whole.
func (s *screen) formProblem(f *vmForm) el {
	p := s.palette()
	return fluidui.FlexRow(
		icon("form-problem-icon", lucide.TriangleAlert, 16, p.bad),
		text("form-problem", "").Grow(1).Basis(px(0)).MinWidth(px(0)).BindText(f.problem),
	).ID("form-problem-box").Align(fluidui.AlignCenter).Gap(space3).Padding(space2, space3+2).Fluid().Background(fluidui.Solid(p.badWash)).Radius(radiusCard).
		BindVisible(fluidui.Computed(f.problem, func(t string) bool { return t != "" }))
}

func (s *screen) placeFields(f *vmForm) el {
	if len(f.zones) == 0 {
		hint := ""
		switch {
		case f.zones == nil:
			hint = "Reading the regions…"
		case f.zonesProblem != "":
			hint = "The zones of this project could not be read, so type one: " + f.zonesProblem
		case f.asked[0] != "":
			hint = "This project offers no zones, so type one."
		}
		return fluidui.FlexColumn(
			s.pair("form-place",
				s.vmField(f, "form-region", "Region", "", s.vmInput(f, "form-region", f.region, func() { s.mend(f.problems["form-zone"]) })),
				s.vmField(f, "form-zone", "Zone", "", s.vmInput(f, "form-zone", f.zone, func() { s.typed(f) }))),
			small("form-place-hint", hint).Fluid(),
		).ID("form-place-typed").Gap(6).Fluid()
	}
	changed := func() {
		s.mend(f.problems["form-region"], f.problems["form-zone"])
		s.post(func() { s.lookUp(f); s.render() })
	}
	regions := options(slices.Sorted(maps.Keys(f.zones)), f.region.Get())
	return s.pair("form-place",
		s.vmField(f, "form-region", "Region", "", fluidui.Select().Options(regions).BindValue(f.region).OnChange(func(r string) {
			f.zone.Set(zoneIn(f.zones[r], r, f.zone.Get()))
			changed()
		})),
		s.vmField(f, "form-zone", "Zone", "", fluidui.Select().Options(options(f.zones[f.region.Get()], f.zone.Get())).BindValue(f.zone).
			OnChange(func(string) { changed() })))
}

// zoneIn is the zone to go to in another region: that of the same letter as the
// old one if there is one.
func zoneIn(zones []string, region, old string) string {
	if same := region + old[max(0, strings.LastIndex(old, "-")):]; slices.Contains(zones, same) {
		return same
	}
	if len(zones) > 0 {
		return zones[0]
	}
	return old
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

// titled puts the name of each group above it, which a select does not show itself.
func titled(options []fluidui.SelectOption) []fluidui.SelectOption {
	var out []fluidui.SelectOption
	for i, o := range options {
		if i == 0 || options[i-1].Group != o.Group {
			out = append(out, fluidui.SelectOption{Value: fmt.Sprint("title-", i), Label: o.Group, Kind: fluidui.MenuLabel})
		}
		o.Group = ""
		out = append(out, o)
	}
	return out
}

func (s *screen) imageFields(f *vmForm) []el {
	if f.images == nil {
		return []el{s.vmField(f, "form-image", "Image", "", fluidui.Select().Placeholder("Reading the images…").Disabled())}
	}
	var out []el
	if f.images.Notice != "" {
		p := s.palette()
		out = append(out, s.note("form-image-notice", lucide.TriangleAlert, p.warn, p.warnWash, f.images.Notice))
	}
	if len(f.allImages()) == 0 {
		return append(out, s.pair("form-image-typed",
			s.vmField(f, "form-image-project", "Image project", "The project that has the image.", s.vmInput(f, "form-image-project", f.imageProject)),
			s.vmField(f, "form-image", "Image", "", s.vmInput(f, "form-image", f.imageName))))
	}
	var choices []fluidui.SelectOption
	for _, i := range f.allImages() {
		name := i.Name
		if i.Family != "" && i.Family != i.Name {
			name += " (" + i.Family + ")"
		}
		choices = append(choices, fluidui.SelectOption{Value: imageKey(i), Label: name, Group: i.Project})
	}
	choices = titled(choices)
	return append(out, s.vmField(f, "form-image", "Image", "", fluidui.Select().Options(choices).BindValue(f.image).OnChange(func(string) {
		s.mend(f.problems["form-image"])
		s.post(s.render)
	})))
}

// runs is whether a machine type can run an image of that architecture.
func runs(t desktop.MachineType, arch string) bool {
	return arch == "" || t.Arch == "" || t.Arch == arch
}

// machineFor is the machine type to have chosen, given the one that was. A new VM
// gets the first that can run the image if that one cannot. One that exists keeps
// a type that is not listed, but has to be given another for one that cannot work.
func machineFor(types []desktop.MachineType, arch, was string, create bool) string {
	i := slices.IndexFunc(types, func(t desktop.MachineType) bool { return t.Name == was })
	switch {
	case i >= 0 && runs(types[i], arch), i < 0 && !create, len(types) == 0:
		return was
	case !create:
		return ""
	}
	if i := slices.IndexFunc(types, func(t desktop.MachineType) bool { return runs(t, arch) }); i >= 0 {
		return types[i].Name
	}
	return ""
}

// settleMachine keeps the machine type one that can be had, once all is known.
func (f *vmForm) settleMachine() {
	if f.ready && f.waiting() == "" && len(f.machines.Types) > 0 {
		f.machine.Set(machineFor(f.machines.Types, f.chosenImage().Arch, f.machine.Get(), f.edit == ""))
	}
}

func (s *screen) machineField(f *vmForm) el {
	const id, name = "form-type", "Type"
	switch {
	case f.machines == nil:
		return s.vmField(f, id, name, "", fluidui.Select().Placeholder("Reading the machine types…").Disabled())
	case len(f.machines.Types) == 0:
		return s.vmField(f, id, name, "", fluidui.Select().Placeholder("Enter a project and a zone first").Disabled())
	}
	arch, now := f.chosenImage().Arch, f.machine.Get()
	var out []fluidui.SelectOption
	for _, t := range f.machines.Types {
		if !runs(t, arch) {
			continue
		}
		group := "All others"
		if t.Common {
			group = "Recommended"
		}
		out = append(out, fluidui.SelectOption{Value: t.Name, Label: t.Name + ": " + describeMachine(t), Group: group})
	}
	hint := f.machines.Notice
	if hint == "" && len(out) < len(f.machines.Types) {
		hint = "Only those that can run the image (" + arch + ")."
	}
	if now != "" && !slices.ContainsFunc(out, func(o fluidui.SelectOption) bool { return o.Value == now }) {
		out = append([]fluidui.SelectOption{{Value: now, Label: now + " (current)", Group: "Now"}}, out...)
	}
	out = titled(out)
	return s.vmField(f, id, name, hint, fluidui.Select().Options(out).Placeholder("Choose a machine type").BindValue(f.machine).OnChange(func(string) {
		s.mend(f.problems[id])
		s.post(s.render)
	}))
}

// reviewForm says what creating or changing the VM would do, and asks.
func (s *screen) reviewForm() {
	f := s.form
	if f == nil || !f.ready || f.waiting() != "" {
		return
	}
	if field := f.check(); field != "" {
		s.showProblem(field)
		return
	}
	cfg := f.config()
	f.checking = true
	s.render()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), lookupTime)
		defer cancel()
		plan, err := s.svc.PlanVM(ctx, cfg, f.edit == "")
		s.post(func() {
			f.checking = false
			switch {
			case s.form != f || s.at.page != pageForm: // the user has left
				s.render()
			case err != nil:
				s.showProblem(f.refuse(err))
			case f.config() != cfg: // changed meanwhile, so this is not what was asked
				s.render()
			default:
				s.render()
				s.showPlan(f, plan)
			}
		})
	}()
}

// planLine is a line of the review.
type planLine struct{ id, name, value string }

// settings are what core calls the settings that can change, as the form does.
var settings = map[string]string{
	"username": "Username", "user domain": "Email domain", "machine type": "Type", "boot disk size": "Boot disk (GB)", "port mapping": "Ports", "port labels": "Port labels",
}

// planLines are what the review lists: all of a new VM, or what changes.
func planLines(plan desktop.VMPlan, machine string) []planLine {
	cfg := plan.Config
	if plan.Create {
		account := cfg.Username
		if cfg.UserDomain != "" {
			account += "@" + cfg.UserDomain
		}
		return []planLine{
			{"type", "Type", cmp.Or(machine, cfg.MachineType)}, {"disk", "Boot disk", cfg.BootDiskGB + " GB"},
			{"image", "Image", cfg.Image + " (" + cfg.ImageProject + ")"}, {"zone", "Zone", cfg.Zone}, {"project", "Project", cfg.Project},
			{"ports", "Ports", describePorts(cfg.Ports, cfg.PortLabels)}, {"access", "Access for", account},
		}
	}
	var out []planLine
	for i, c := range plan.Changes {
		list := func(v string) string {
			return cmp.Or(strings.ReplaceAll(strings.ReplaceAll(v, " ", ""), ",", ", "), "none")
		}
		if c.Field == "port labels" { // which may have spaces
			list = func(v string) string {
				return cmp.Or(strings.ReplaceAll(strings.ReplaceAll(v, ",", ", "), ":", " "), "none")
			}
		}
		out = append(out, planLine{fmt.Sprint("change-", i), cmp.Or(settings[c.Field], sentence(c.Field)), list(c.From) + " → " + list(c.To)})
	}
	if len(out) == 0 {
		out = append(out, planLine{"same", "Changes", "None. Updating repairs what is missing or was changed elsewhere."})
	}
	return out
}

func (s *screen) showPlan(f *vmForm, plan desktop.VMPlan) {
	cfg, p := plan.Config, s.palette()
	problem := fluidui.NewProperty("")
	var rows, children []el
	title, verb, variant := "Create "+cfg.Name+"?", "Create VM", fluidui.Default
	if !plan.Create {
		title, verb = "Update "+cfg.Name+"?", "Update VM"
	}
	if plan.Replaces {
		verb, variant = "Update, maybe recreate", fluidui.Destructive
		children = append(children, s.note("plan-replaces", lucide.TriangleAlert, p.bad, p.badWash,
			"This may destroy the VM and create it anew, and lose everything on its boot disk. Copy what you need first. Data disks are kept."))
	}
	machine := ""
	if f.machines != nil {
		for _, t := range f.machines.Types {
			if t.Name == cfg.MachineType {
				machine = fmt.Sprintf("%s, %d vCPU, %s GB", t.Name, t.CPUs, memory(t))
			}
		}
	}
	for _, l := range planLines(plan, machine) {
		rows = append(rows, fact("plan-"+l.id, l.name, text("plan-"+l.id+"-value", l.value).Basis(px(0))))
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
