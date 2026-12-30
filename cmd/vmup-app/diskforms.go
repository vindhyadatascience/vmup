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

	"github.com/vindhyadatascience/vmup/internal/desktop"
)

// diskForm is a data disk being made, or one that exists being taken over. It
// outlasts its dialog, so that the review can lead back to it.
type diskForm struct {
	existing                                bool
	name, project, region, zone, kind, size *fluidui.Property[string]

	regions, zones *fluidui.Property[[]fluidui.SelectOption]
	typed          *fluidui.Property[bool]   // there are no zones to choose from
	hint           *fluidui.Property[string] // about the zone
	byRegion       map[string][]string
	asked          string // the project whose zones were read last
	typing         *time.Timer
}

func newDiskForm(existing bool, project, zone string) *diskForm {
	region := zone[:max(0, strings.LastIndex(zone, "-"))]
	return &diskForm{
		existing: existing, name: fluidui.NewProperty(""), project: fluidui.NewProperty(project),
		region: fluidui.NewProperty(region), zone: fluidui.NewProperty(zone),
		kind: fluidui.NewProperty("pd-balanced"), size: fluidui.NewProperty("50"),
		regions: fluidui.NewProperty(options(nil, region)), zones: fluidui.NewProperty(options(nil, zone)),
		typed: fluidui.NewProperty(false), hint: fluidui.NewProperty("Reading the zones…"),
	}
}

func (f *diskForm) config() desktop.DiskConfig {
	return desktop.DiskConfig{Name: f.name.Get(), Project: f.project.Get(), Zone: f.zone.Get(), Type: f.kind.Get(), SizeGB: f.size.Get()}
}

// offer takes the zones of the project, or why there are none.
func (f *diskForm) offer(byRegion map[string][]string, err error) {
	f.byRegion = byRegion
	hint := "A disk can only be attached to VMs in its own zone."
	if f.existing {
		hint = "Where the disk is."
	}
	switch {
	case err != nil:
		hint = "The zones of this project could not be read, so type one: " + err.Error()
	case len(byRegion) == 0 && f.asked != "":
		hint = "This project offers no zones, so type one."
	}
	f.hint.Set(hint)
	if len(byRegion) > 0 {
		region, zone := f.region.Get(), f.zone.Get()
		if typed := zone[:max(0, strings.LastIndex(zone, "-"))]; f.typed.Get() && byRegion[typed] != nil {
			region = typed
		}
		f.choose(region, zone)
	}
	f.typed.Set(len(byRegion) == 0)
}

// choose sets the region and zone, and what else there is.
func (f *diskForm) choose(region, zone string) {
	f.regions.Set(options(slices.Sorted(maps.Keys(f.byRegion)), region))
	f.region.Set(region)
	f.zones.Set(options(f.byRegion[region], zone))
	f.zone.Set(zone) // a select goes to its first option when the options change
}

// newDisk makes a data disk, or takes over one that exists.
func (s *screen) newDisk(existing bool) {
	f := newDiskForm(existing, "", "us-central1-a")
	s.openDiskForm(f)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), lookupTime)
		defer cancel()
		project := s.svc.CurrentProject(ctx)
		s.post(func() {
			if f.project.Get() == "" { // else the user was faster
				f.project.Set(project)
			}
			s.lookUpZones(f)
		})
	}()
}

// lookUpZones reads the zones of the form's project.
func (s *screen) lookUpZones(f *diskForm) {
	project := strings.TrimSpace(f.project.Get())
	if project == f.asked && f.byRegion != nil {
		return
	}
	f.asked = project
	if project == "" {
		f.offer(nil, nil)
		return
	}
	f.hint.Set("Reading the zones…")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), lookupTime)
		defer cancel()
		zones, err := s.svc.Zones(ctx, project)
		s.post(func() {
			if f.asked == project {
				f.offer(zones, err)
			}
		})
	}()
}

func (s *screen) openDiskForm(f *diskForm) {
	d := s.newDialogForm()
	hint := "Lowercase letters, digits and hyphens."
	if f.existing {
		hint = "The disk's name in Google Cloud."
	}
	project := fluidui.Input().OnChange(func(string) {
		if f.typing != nil {
			f.typing.Stop()
		}
		f.typing = time.AfterFunc(500*time.Millisecond, func() { s.post(func() { s.lookUpZones(f) }) })
	})
	region := fluidui.Select().BindOptions(f.regions).BindValue(f.region).OnChange(func(r string) {
		s.post(func() { f.choose(r, zoneIn(f.byRegion[r], r, f.zone.Get())) })
	})
	zone := d.field("newdisk-zone", "zone", "Zone", "", "Enter a zone.", f.zone, fluidui.Select().BindOptions(f.zones))
	typed := d.also(d.fields[0], "newdisk-zone-typed", "Zone", "", fluidui.Input())
	fields := []el{
		d.field("newdisk-name", "disk name", "Name", hint, "Give the disk a name.", f.name, fluidui.Input()),
		d.field("newdisk-project", "project ID", "Project ID", "The Google Cloud project it belongs to.", "Enter the ID of a project.", f.project, project),
		fluidui.FlexColumn(
			halves("newdisk-place", field("newdisk-region", "Region", "", region), zone).
				BindVisible(fluidui.Computed(f.typed, func(t bool) bool { return !t })),
			typed.BindVisible(f.typed),
			small("newdisk-zone-about", "").Fluid().BindText(f.hint),
		).ID("newdisk-where").Gap(6).Fluid(),
	}
	d.fields = append(d.fields[1:], d.fields[0]) // in the order they are on the screen
	if f.existing {
		s.openDialog("Import a disk", "vmup then manages a disk that is already in Google Cloud. The disk and its data stay as they are.", 480, append(fields,
			s.problemText("newdisk-problem", d.problem),
			s.footer(button("newdisk-ok", "Import", 0, fluidui.Default, func() {
				d.submit(func() error { _, err := s.svc.ImportDisk(f.config()); return err }, s.showDisks)
			})))...)
		s.ui.FocusWidget("newdisk-name")
		return
	}
	s.openDialog("New data disk", "It keeps your files when a VM is destroyed.", 480, append(fields,
		halves("newdisk-size-row",
			d.field("newdisk-type", "disk type", "Type", "", "", f.kind, fluidui.Select().Options(diskTypes)),
			d.field("newdisk-size", "disk size", "Size (GB)", "At least 10. It can only grow.", "Enter a size.", f.size, fluidui.Input())),
		s.problemText("newdisk-problem", d.problem),
		s.footer(button("newdisk-ok", "Review…", 0, fluidui.Default, func() {
			var plan desktop.DiskPlan
			cfg := f.config()
			d.submit(func() (err error) {
				ctx, cancel := context.WithTimeout(context.Background(), lookupTime)
				defer cancel()
				plan, err = s.svc.PlanDisk(ctx, cfg)
				return err
			}, func() {
				c := plan.Config
				s.reviewDisk("Create disk "+c.Name+"?", "Create disk", plan, [][2]string{
					{"Size", fmt.Sprintf("%d GB", plan.ToGB)}, {"Type", diskType(c.Type)}, {"Zone", c.Zone}, {"Project", c.Project},
				}, "", func() { s.openDiskForm(f) }, s.svc.CreateDisk)
			})
		})))...)
	s.ui.FocusWidget("newdisk-name")
}

// showDisks closes the dialog and goes to where the work it started is shown.
func (s *screen) showDisks() {
	s.closeDialog()
	s.go_(place{page: pageDisks})
}

// reviewDisk says what a plan would do, and does it or goes back. Its button does not
// get the keyboard: a second Enter in the form must not create what costs money.
func (s *screen) reviewDisk(title, verb string, plan desktop.DiskPlan, facts [][2]string, note string, back func(), apply func(desktop.DiskPlan) (int, error)) {
	problem := fluidui.NewProperty("")
	var rows []el
	for i, f := range facts {
		id := fmt.Sprint("diskplan-", i)
		rows = append(rows, fact(id, f[0], text(id+"-value", f[1]).Truncate()))
	}
	if plan.MonthlyUSD > 0 {
		note = strings.TrimSpace(note + fmt.Sprintf(" It will cost roughly $%.2f a month, whether attached or not.", plan.MonthlyUSD))
	}
	s.openDialog(title, "", 440,
		fluidui.FlexColumn(withRules("diskplan", rows)...).ID("diskplan-rows").Fluid().Border(1, fluidui.Paint{Theme: fluidui.ColorBorder}).Radius(radiusCard).ClipContent(),
		small("diskplan-note", note).Fluid(),
		s.problemText("diskplan-problem", problem),
		s.footer(button("diskplan-back", "Back", 0, fluidui.Outline, func() { s.post(back) }),
			button("diskplan-ok", verb, 0, fluidui.Default, func() {
				s.submit(problem, func() error { _, err := apply(plan); return err }, s.showDisks)
			})))
}

func (s *screen) resizeDisk(d desktop.DataDisk) {
	s.openResize(d, fluidui.NewProperty(d.SizeGB))
}

func (s *screen) openResize(disk desktop.DataDisk, size *fluidui.Property[string]) {
	d := s.newDialogForm()
	s.openDialog("Make "+disk.Name+" larger", "", 400,
		d.field("resize-size", "disk size", "New size (GB)", "It has "+disk.SizeGB+" GB now. Disks can grow but not shrink.", "Enter a size.", size, fluidui.Input()),
		s.problemText("resize-problem", d.problem),
		s.footer(button("resize-ok", "Review…", 0, fluidui.Default, func() {
			var plan desktop.DiskPlan
			want := size.Get()
			d.submit(func() (err error) {
				ctx, cancel := context.WithTimeout(context.Background(), lookupTime)
				defer cancel()
				plan, err = s.svc.PlanResize(ctx, disk.Name, want)
				return err
			}, func() {
				s.reviewDisk("Make "+disk.Name+" larger?", "Make larger", plan, [][2]string{
					{"Size now", fmt.Sprintf("%d GB", plan.FromGB)}, {"New size", fmt.Sprintf("%d GB", plan.ToGB)},
				}, "It cannot be shrunk again. The filesystem on it does not grow by itself; do that on the VM.", func() { s.openResize(disk, size) }, s.svc.ResizeDisk)
			})
		})))
	d.focus(d.fields[0])
}

// attaches is whether a disk can be attached to one more VM. A disk in use can
// only be shared, and only if it already is.
func attaches(d desktop.DataDisk) bool { return len(d.Users) == 0 || d.ReadOnly }

// attachable are the running VMs and the disks that can be brought together,
// given the name of one or the other.
func attachable(st desktop.State, vm, disk string) (vms []desktop.VM, disks []desktop.DataDisk) {
	for _, v := range st.VMs {
		for _, d := range st.Disks {
			if vm != "" && v.Name != vm || disk != "" && d.Name != disk || v.State != desktop.VMRunning || !attaches(d) ||
				v.Project != d.Project || v.Zone != d.Zone || slices.Contains(d.Users, v.Name) {
				continue
			}
			if !slices.ContainsFunc(vms, func(o desktop.VM) bool { return o.Name == v.Name }) {
				vms = append(vms, v)
			}
			if !slices.ContainsFunc(disks, func(o desktop.DataDisk) bool { return o.Name == d.Name }) {
				disks = append(disks, d)
			}
		}
	}
	return vms, disks
}

// cannotAttach says why there is nothing to choose from, and what to do about it.
func (s *screen) cannotAttach(vm, disk string) {
	if v := s.vm(vm); v != nil {
		s.openDialog("Nothing to attach", fmt.Sprintf("There is no free data disk in this VM's project (%s) and zone (%s). Create one there first.", v.Project, v.Zone), 440,
			s.footer(button("attach-new", "New disk…", 0, fluidui.Default, func() {
				s.post(func() {
					f := newDiskForm(false, v.Project, v.Zone)
					s.openDiskForm(f)
					s.lookUpZones(f)
				})
			})))
		return
	}
	if d := s.disk(disk); d != nil {
		other := ""
		if len(d.Users) > 0 {
			other = "other "
		}
		s.openDialog("No VM to attach it to", fmt.Sprintf("No %srunning VM is in this disk's project (%s) and zone (%s). A disk can only be attached to a VM in the same place, "+
			"and the VM has to run so that the disk can be mounted.", other, d.Project, d.Zone), 440, s.footer())
	}
}

func mountPoint(disk string) string { return "/mnt/disks/" + disk }

// attachDisk attaches a data disk to a VM, starting from either.
func (s *screen) attachDisk(vm, disk string) {
	vms, disks := attachable(s.state, vm, disk)
	if len(disks) == 0 {
		s.cannotAttach(vm, disk)
		return
	}
	diskOf, userOf := map[string]desktop.DataDisk{}, map[string]string{}
	var diskNames, vmNames []fluidui.SelectOption
	for _, d := range disks {
		diskOf[d.Name] = d
		diskNames = append(diskNames, fluidui.SelectOption{Value: d.Name, Label: fmt.Sprintf("%s (%s GB, %s)", d.Name, d.SizeGB, strings.ToLower(diskType(d.Type)))})
	}
	for _, v := range vms {
		userOf[v.Name] = v.Username
		vmNames = append(vmNames, fluidui.SelectOption{Value: v.Name, Label: v.Name})
	}
	start := func(d desktop.DataDisk, wanted string) string {
		if len(d.Users) > 0 {
			return "ro"
		}
		return wanted
	}
	wanted := "rw" // of a disk that no VM uses
	toDisk, toVM := fluidui.NewProperty(disks[0].Name), fluidui.NewProperty(vms[0].Name)
	access, fs := fluidui.NewProperty(start(disks[0], wanted)), fluidui.NewProperty("ext4")
	mount, format := fluidui.NewProperty(true), fluidui.NewProperty(false)
	point, owner := fluidui.NewProperty(mountPoint(disks[0].Name)), fluidui.NewProperty(vms[0].Username)
	free := fluidui.Computed(toDisk, func(name string) bool { return len(diskOf[name].Users) == 0 })
	writable := fluidui.Computed2(free, access, func(free bool, a string) bool { return free && a == "rw" })
	blank := fluidui.Computed2(fluidui.Computed2(toDisk, writable, func(name string, w bool) bool { return w && !diskOf[name].Formatted }), mount,
		func(a, b bool) bool { return a && b })

	f := s.newDialogForm()
	title := "Attach a disk to " + vm
	var which el
	if disk != "" {
		title = "Attach " + disk
		old := toVM.Get()
		which = f.field("attach-vm", "VM", "VM", "Running VMs in the disk's project and zone.", "", toVM, fluidui.Select().Options(vmNames).OnChange(func(v string) {
			if owner.Get() == userOf[old] { // not typed
				owner.Set(userOf[v])
			}
			old = v
		}))
	} else {
		old := toDisk.Get()
		which = f.field("attach-disk", "disk", "Disk", "", "", toDisk, fluidui.Select().Options(diskNames).OnChange(func(d string) {
			if point.Get() == mountPoint(old) {
				point.Set(mountPoint(d))
			}
			old = d
			access.Set(start(diskOf[d], wanted))
		}))
	}
	s.openDialog(title, "", 480,
		which,
		field("attach-access", "Access", "", fluidui.Select().Options([]fluidui.SelectOption{
			{Value: "rw", Label: "Read and write, for one VM at a time"},
			{Value: "ro", Label: "Read only, several VMs can share it"},
		}).BindValue(access).BindEnabled(free).OnChange(func(a string) {
			if free.Get() {
				wanted = a
			}
		})),
		small("attach-shared", "Other VMs use this disk, so it can only be read.").Fluid().BindVisible(fluidui.Computed(free, func(f bool) bool { return !f })),
		s.check("attach-mount", "Mount it now and whenever the VM starts", mount),
		halves("attach-where",
			f.field("attach-point", "mount point", "Folder on the VM", "Where its files appear.", "", point, fluidui.Input()),
			f.field("attach-owner", "owner", "Owner", "The user who can write to it.", "", owner, fluidui.Input()).BindVisible(writable),
		).BindVisible(mount),
		fluidui.FlexColumn(
			field("attach-fs", "Filesystem", "The disk is formatted with it if it is blank.", fluidui.Select().Options([]fluidui.SelectOption{
				{Value: "ext4", Label: "ext4 (recommended)"}, {Value: "xfs", Label: "xfs"},
			}).BindValue(fs)),
			s.check("attach-format", "Format it even if it is not blank. This erases it.", format),
		).ID("attach-blank").Gap(space3).Fluid().BindVisible(blank),
		s.problemText("attach-problem", f.problem),
		s.footer(button("attach-ok", "Attach", 0, fluidui.Default, func() {
			at := desktop.Attachment{Disk: toDisk.Get(), VM: toVM.Get(), ReadOnly: !writable.Get(), Mount: mount.Get(), MountPoint: point.Get(),
				Format: blank.Get() && format.Get(), FSType: fs.Get()}
			if !at.ReadOnly {
				at.Owner = owner.Get()
			}
			f.submit(func() error { _, err := s.svc.AttachDisk(at); return err }, nil)
		}).BindText(fluidui.Computed2(blank, format, func(blank, format bool) string {
			if blank && format {
				return "Format and attach…"
			}
			return "Attach"
		}))))
}

// allOfThem stands for every choice in detach. It is not a name a VM or disk can have.
const allOfThem = "all of them"

// detachDisk detaches a disk from one or all of the VMs that use it.
func (s *screen) detachDisk(disk string, vms []string) {
	s.detach("Detach "+disk+" from "+vms[0]+"?", "Detach "+disk, "From", "VM", vms, func(vm string) (int, error) {
		if vm == allOfThem {
			vm = ""
		}
		return s.svc.DetachDisk(disk, vm)
	})
}

// detachFrom detaches one or all of a VM's disks.
func (s *screen) detachFrom(vm string) {
	v := s.vm(vm)
	if v == nil || len(v.Disks) == 0 {
		return
	}
	var disks []string
	for _, d := range v.Disks {
		disks = append(disks, d.Name)
	}
	s.detach("Detach "+disks[0]+" from "+vm+"?", "Detach from "+vm, "Disk", "disk", disks, func(disk string) (int, error) {
		if disk == allOfThem {
			return s.svc.DetachDisks(vm, disks)
		}
		return s.svc.DetachDisk(disk, vm)
	})
}

// detach asks before detaching the only one of names, or which of them.
func (s *screen) detach(one, several, label, noun string, names []string, do func(string) (int, error)) {
	which, problem := fluidui.NewProperty(names[0]), fluidui.NewProperty("")
	title := one
	var children []el
	if len(names) > 1 {
		title = several
		which.Set(allOfThem)
		all := "All " + plural(len(names), noun)
		if len(names) == 2 {
			all = "Both " + noun + "s"
		}
		choices := append([]fluidui.SelectOption{{Value: allOfThem, Label: all}}, options(names, "")...)
		children = append(children, field("detach-which", label, "", fluidui.Select().Options(choices).BindValue(which)))
	}
	children = append(children, s.problemText("detach-problem", problem), s.footer(button("detach-ok", "Detach", 0, fluidui.Default, func() {
		name := which.Get()
		s.submit(problem, func() error { _, err := do(name); return err }, nil)
	})))
	s.openDialog(title, "On a running VM it is unmounted first, so close what uses its files. The data on it is kept.", 440, children...)
}
