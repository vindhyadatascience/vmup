//go:build !linux || desktop

package main

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"

	"github.com/vindhyadatascience/vmup/internal/desktop"
)

type disksInputs struct {
	loaded  bool
	disks   []desktop.DataDisk
	busy    map[string]string
	dark    bool
	compact bool
	wide    bool
}

func (s *screen) renderDisks() {
	in := disksInputs{loaded: s.state.Loaded, disks: s.state.Disks, busy: map[string]string{}, dark: s.palette().dark, compact: s.compact(), wide: s.width >= wideFrom}
	for _, o := range s.state.Ops {
		if o.Status == desktop.OpRunning && o.Disk != "" {
			in.busy[o.Disk] = o.Title
		}
	}
	s.region("page", in, func() el { return s.disksPage(in) })
}

var diskTypes = []fluidui.SelectOption{
	{Value: "pd-balanced", Label: "Balanced, solid state"},
	{Value: "pd-ssd", Label: "Fast, solid state"},
	{Value: "pd-standard", Label: "Standard, hard disk"},
}

func diskType(t string) string {
	for _, o := range diskTypes {
		if o.Value == t {
			return o.Label
		}
	}
	return t
}

func (s *screen) disksPage(in disksInputs) el {
	if !in.loaded {
		return fluidui.FlexColumn(fluidui.NewSpinner().ID("disks-spinner").Size(24, 24), text("disks-loading", "Reading the disks…").Muted()).Gap(space3).Center().Fill()
	}
	if len(in.disks) == 0 {
		return empty("no-data-disks", lucide.HardDrive, "No data disks yet",
			"A data disk keeps your files when a VM is destroyed, and can move from one VM to the next.",
			button("disk-new", "New disk…", lucide.Plus, fluidui.Default, func() { s.newDisk(false) }),
			button("disk-import", "Import…", lucide.Import, fluidui.Outline, func() { s.newDisk(true) }))
	}
	var rows []el
	for _, d := range in.disks {
		rows = append(rows, s.diskRow(d, in.busy[d.Name]))
	}
	width := pageWidth
	if in.wide {
		width = widePage
	}
	return scrollRegion("page", width, fluidui.FlexColumn(withRules("disks", rows)...).ID("disks-card").Fluid().
		Background(fluidui.Paint{Theme: fluidui.ColorCard}).Border(1, fluidui.Paint{Theme: fluidui.ColorBorder}).Radius(radiusCard).ClipContent())
}

func (s *screen) diskRow(d desktop.DataDisk, busy string) el {
	id := "disk-" + d.Name
	where := "Not attached"
	if len(d.Users) > 0 {
		where = "Attached to " + strings.Join(d.Users, ", ")
		if d.ReadOnly {
			where += ", read only"
		}
	}
	state := small(id+"-where", where).Truncate()
	if d.StatusError != "" {
		state = fluidui.Text(d.StatusError).ID(id + "-where").FontSize(textSmall).Color(s.palette().bad).Truncate()
	}
	var actions []el
	if busy != "" {
		actions = append(actions, fluidui.NewSpinner().ID(id+"-busy").Size(16, 16).NoShrink(), small(id+"-busy-text", busy+"…"))
	} else {
		if len(d.Users) == 0 || d.ReadOnly {
			actions = append(actions, button(id+"-attach", "Attach…", 0, fluidui.Outline, func() { s.attachDisk("", d.Name) }))
		}
		if len(d.Users) > 0 {
			actions = append(actions, button(id+"-detach", "Detach…", 0, fluidui.Outline, func() { s.detachDisk(d.Name, d.Users) }))
		}
		actions = append(actions, menu(id+"-menu", "More for "+d.Name, []fluidui.SelectOption{
			{Value: "resize", Label: "Make larger…"},
			{Kind: fluidui.MenuSeparator, Value: "sep"},
			{Value: "delete", Label: "Delete…", Variant: fluidui.Destructive, Disabled: len(d.Users) > 0},
		}, func(v string) {
			if v == "resize" {
				s.resizeDisk(d)
				return
			}
			s.start("Could not delete "+d.Name, func() (int, error) { return s.svc.DeleteDisk(d.Name) })
		}))
	}
	facts := fmt.Sprintf("%s GB · %s · %s", d.SizeGB, diskType(d.Type), d.Zone)
	return row(id, append([]el{
		icon(id+"-icon", lucide.HardDrive, 18, fluidui.ColorMutedForeground),
		fluidui.FlexColumn(
			text(id+"-name", d.Name).Weight(500).Truncate(),
			small(id+"-facts", facts).Truncate(),
			state,
		).ID(id + "-text").Gap(1).Grow(1).Basis(px(0)).MinWidth(px(0)),
	}, actions...)...).Padding(space3, space3+2)
}

// newDisk makes a data disk, or takes over one that exists.
func (s *screen) newDisk(existing bool) {
	name, project, zone := fluidui.NewProperty(""), fluidui.NewProperty(""), fluidui.NewProperty("us-central1-a")
	kind, size, problem := fluidui.NewProperty("pd-balanced"), fluidui.NewProperty("50"), fluidui.NewProperty("")
	zones := fluidui.NewProperty(options([]string{"us-central1-a"}, ""))
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), lookupTime)
		defer cancel()
		id := s.svc.CurrentProject(ctx)
		project.Set(id)
		if byRegion, err := s.svc.Zones(ctx, id); err == nil {
			var all []string
			for _, r := range slices.Sorted(maps.Keys(byRegion)) {
				all = append(all, byRegion[r]...)
			}
			zones.Set(options(all, "us-central1-a"))
		}
	}()
	config := func() desktop.DiskConfig {
		return desktop.DiskConfig{Name: name.Get(), Project: project.Get(), Zone: zone.Get(), Type: kind.Get(), SizeGB: size.Get()}
	}
	input := func(p *fluidui.Property[string]) el { return fluidui.Input().BindValue(p) }
	fields := []el{
		field("newdisk-name", "Name", "Lowercase letters, digits and hyphens.", input(name)),
		field("newdisk-project", "Project ID", "", input(project)),
		field("newdisk-zone", "Zone", "A disk can only be attached to VMs in its own zone.", fluidui.Select().BindOptions(zones).BindValue(zone)),
	}
	if existing {
		fields[0] = field("newdisk-name", "Name", "The disk's name in Google Cloud.", input(name))
		fields = append(fields, s.problemText("newdisk-problem", problem), s.footer(button("newdisk-ok", "Import", 0, fluidui.Default, func() {
			s.submit(problem, func() error { _, err := s.svc.ImportDisk(config()); return err }, nil)
		})))
		s.openDialog("Import a disk", "vmup then manages a disk that is already in Google Cloud. The disk and its data stay as they are.", 440, fields...)
		return
	}
	half := func(e el) el { return e.Basis(px(0)).Grow(1).MinWidth(px(0)) }
	fields = append(fields,
		fluidui.FlexRow(
			half(field("newdisk-type", "Type", "", fluidui.Select().Options(diskTypes).BindValue(kind))),
			half(field("newdisk-size", "Size (GB)", "", input(size))),
		).ID("newdisk-size-row").Gap(space3).Fluid(),
		small("newdisk-grow", "At least 10 GB. It can grow later, but not shrink."),
		s.problemText("newdisk-problem", problem),
		s.footer(button("newdisk-ok", "Review…", 0, fluidui.Default, func() {
			var plan desktop.DiskPlan
			s.submit(problem, func() (err error) {
				ctx, cancel := context.WithTimeout(context.Background(), lookupTime)
				defer cancel()
				plan, err = s.svc.PlanDisk(ctx, config())
				return err
			}, func() {
				c := plan.Config
				s.reviewDisk("Create disk "+c.Name+"?", "Create disk", plan, [][2]string{
					{"Size", fmt.Sprintf("%d GB", plan.ToGB)}, {"Type", diskType(c.Type)}, {"Zone", c.Zone}, {"Project", c.Project},
				}, "", s.svc.CreateDisk)
			})
		})))
	s.openDialog("New data disk", "It keeps your files when a VM is destroyed.", 440, fields...)
}

func (s *screen) reviewDisk(title, verb string, plan desktop.DiskPlan, facts [][2]string, note string, apply func(desktop.DiskPlan) (int, error)) {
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
		small("diskplan-note", note),
		s.problemText("diskplan-problem", problem),
		s.footer(button("diskplan-ok", verb, 0, fluidui.Default, func() {
			s.submit(problem, func() error { _, err := apply(plan); return err }, nil)
		})))
}

func (s *screen) resizeDisk(d desktop.DataDisk) {
	size, problem := fluidui.NewProperty(d.SizeGB), fluidui.NewProperty("")
	s.openDialog("Make "+d.Name+" larger", "", 400,
		field("resize-size", "New size (GB)", "It has "+d.SizeGB+" GB now. Disks can grow but not shrink.", fluidui.Input().BindValue(size)),
		s.problemText("resize-problem", problem),
		s.footer(button("resize-ok", "Review…", 0, fluidui.Default, func() {
			var plan desktop.DiskPlan
			s.submit(problem, func() (err error) {
				ctx, cancel := context.WithTimeout(context.Background(), lookupTime)
				defer cancel()
				plan, err = s.svc.PlanResize(ctx, d.Name, size.Get())
				return err
			}, func() {
				s.reviewDisk("Make "+d.Name+" larger?", "Make larger", plan, [][2]string{
					{"Size now", fmt.Sprintf("%d GB", plan.FromGB)}, {"New size", fmt.Sprintf("%d GB", plan.ToGB)},
				}, "The filesystem on it does not grow by itself; do that on the VM.", s.svc.ResizeDisk)
			})
		})))
}

// attachDisk attaches a data disk to a VM, starting from either.
func (s *screen) attachDisk(vm, disk string) {
	together := func(v desktop.VM, d desktop.DataDisk) bool {
		return v.Project == d.Project && v.Zone == d.Zone && !slices.Contains(d.Users, v.Name)
	}
	// A disk in use can only be shared, and only if it already is.
	free := func(d desktop.DataDisk) bool { return len(d.Users) == 0 || d.ReadOnly }
	var vms []string
	disks := map[string]desktop.DataDisk{}
	var names []string
	for _, v := range s.state.VMs {
		for _, d := range s.state.Disks {
			if (vm == "" || v.Name == vm) && (disk == "" || d.Name == disk) && v.State == desktop.VMRunning && together(v, d) && free(d) {
				if !slices.Contains(vms, v.Name) {
					vms = append(vms, v.Name)
				}
				if _, ok := disks[d.Name]; !ok {
					names = append(names, d.Name)
				}
				disks[d.Name] = d
			}
		}
	}
	if len(names) == 0 {
		why := "No other running VM is in this disk's project and zone. A disk can only be attached to a VM in the same place."
		if vm != "" {
			why = "There is no free data disk in this VM's project and zone. Create one there first."
		}
		s.openDialog("Nothing to attach", why, 420, s.footer())
		return
	}
	chosenVM, chosen := fluidui.NewProperty(vms[0]), fluidui.NewProperty(names[0])
	access, problem := fluidui.NewProperty("rw"), fluidui.NewProperty("")
	mount, format := fluidui.NewProperty(true), fluidui.NewProperty(false)
	point := fluidui.NewProperty("/mnt/disks/" + names[0])
	fs := fluidui.NewProperty("ext4")
	is := func(f func(d desktop.DataDisk, access string) bool) fluidui.Ref[bool] {
		return fluidui.Computed2(chosen, access, func(name, a string) bool { return f(disks[name], a) })
	}
	writable := func(d desktop.DataDisk, a string) bool { return a == "rw" && len(d.Users) == 0 }
	blank := fluidui.Computed2(is(func(d desktop.DataDisk, a string) bool { return writable(d, a) && !d.Formatted }), mount, func(a, b bool) bool { return a && b })

	title := "Attach a disk to " + vm
	which := field("attach-disk", "Disk", "", fluidui.Select().Options(options(names, "")).BindValue(chosen).OnChange(func(d string) { point.Set("/mnt/disks/" + d) }))
	if disk != "" {
		title = "Attach " + disk
		which = field("attach-vm", "VM", "Running VMs in the disk's project and zone.", fluidui.Select().Options(options(vms, "")).BindValue(chosenVM))
	}
	s.openDialog(title, "", 460,
		which,
		field("attach-access", "Access", "", fluidui.Select().Options([]fluidui.SelectOption{
			{Value: "rw", Label: "Read and write, for one VM at a time"},
			{Value: "ro", Label: "Read only, several VMs can share it"},
		}).BindValue(access).BindEnabled(is(func(d desktop.DataDisk, _ string) bool { return len(d.Users) == 0 }))),
		s.check("attach-mount", "Mount it now and whenever the VM starts", mount),
		field("attach-point", "Folder on the VM", "", fluidui.Input().BindValue(point)).BindVisible(mount),
		fluidui.FlexColumn(
			field("attach-fs", "Filesystem", "The disk is formatted if it is blank.", fluidui.Select().Options(options([]string{"ext4", "xfs"}, "")).BindValue(fs)),
			s.check("attach-format", "Format it even if it is not blank. This erases it.", format),
		).ID("attach-blank").Gap(space3).Fluid().BindVisible(blank),
		s.problemText("attach-problem", problem),
		s.footer(button("attach-ok", "Attach", 0, fluidui.Default, func() {
			d := disks[chosen.Get()]
			at := desktop.Attachment{Disk: d.Name, VM: chosenVM.Get(), ReadOnly: !writable(d, access.Get()), Mount: mount.Get(), MountPoint: point.Get(),
				Format: blank.Get() && format.Get(), FSType: fs.Get()}
			if v := s.vm(at.VM); v != nil && !at.ReadOnly {
				at.Owner = v.Username
			}
			s.submit(problem, func() error { _, err := s.svc.AttachDisk(at); return err }, nil)
		})))
}

func (s *screen) detachDisk(disk string, vms []string) {
	from, problem := fluidui.NewProperty(vms[0]), fluidui.NewProperty("")
	children := []el{}
	title := "Detach " + disk + " from " + vms[0] + "?"
	if len(vms) > 1 {
		title = "Detach " + disk
		choices := append([]fluidui.SelectOption{{Value: "all of them", Label: fmt.Sprintf("All %d VMs", len(vms))}}, options(vms, "")...)
		children = append(children, field("detach-vm", "From", "", fluidui.Select().Options(choices).BindValue(from)))
	}
	children = append(children, s.problemText("detach-problem", problem), s.footer(button("detach-ok", "Detach", 0, fluidui.Default, func() {
		s.submit(problem, func() error {
			vm := from.Get()
			if vm == "all of them" { // not a name a VM can have
				vm = ""
			}
			_, err := s.svc.DetachDisk(disk, vm)
			return err
		}, nil)
	})))
	s.openDialog(title, "It is unmounted first, so close what uses its files. The data on it is kept.", 420, children...)
}
