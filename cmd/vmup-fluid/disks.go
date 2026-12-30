//go:build !linux || desktop

package main

import (
	"slices"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"

	"github.com/vindhyadatascience/vmup/internal/desktop"
)

// filterFrom is how many disks there are before the page offers to filter them.
const filterFrom = 6

type disksInputs struct {
	loaded bool
	disks  []desktop.DataDisk // those to list
	all    int
	filter string
	busy   map[string]diskWork
	making []diskWork // disks that are not there yet
	dark   bool
	wide   bool
}

// diskWork is what is being done to a disk.
type diskWork struct {
	op         int
	disk, say  string
	cancelling bool
}

func (s *screen) renderDisks() {
	in := disksInputs{loaded: s.state.Loaded, all: len(s.state.Disks), filter: s.find.Get(), busy: map[string]diskWork{}, making: s.newDisks(),
		dark: s.palette().dark, wide: s.wide()}
	if in.all < filterFrom {
		in.filter = ""
	}
	for _, d := range s.state.Disks {
		if matches(in.filter, diskWords(d)) {
			in.disks = append(in.disks, d)
		}
		if o := s.diskOp(d.Name); o != nil {
			in.busy[d.Name] = s.diskWork(*o)
		}
	}
	s.region("page", in, func() el { return s.disksPage(in) })
}

// diskOp is the running operation on a disk, or nil.
func (s *screen) diskOp(disk string) *desktop.Op {
	return s.running(func(o desktop.Op) bool { return o.Disk == disk && !s.asking(o) })
}

func (s *screen) diskWork(o desktop.Op) diskWork {
	w := diskWork{op: o.ID, disk: o.Disk, say: o.Title + "…", cancelling: o.Cancelling}
	if o.Cancelling {
		w.say = "Cancelling…"
	} else if last := s.lastLine(o.ID); last != "" {
		w.say += " · " + last
	}
	return w
}

// newDisks are the disks being created or imported.
func (s *screen) newDisks() []diskWork {
	var out []diskWork
	for _, o := range s.state.Ops {
		if o.Status == desktop.OpRunning && o.Disk != "" && s.disk(o.Disk) == nil {
			out = append(out, s.diskWork(o))
		}
	}
	return out
}

func (s *screen) disk(name string) *desktop.DataDisk {
	if i := slices.IndexFunc(s.state.Disks, func(d desktop.DataDisk) bool { return d.Name == name }); i >= 0 {
		return &s.state.Disks[i]
	}
	return nil
}

// matches reports whether something matches what the user typed. Every word has
// to: one like "zone:us-east1" that property, any other one of them.
func matches(filter string, properties map[string]string) bool {
	has := func(v, word string) bool { return strings.Contains(strings.ToLower(v), word) }
	for _, word := range strings.Fields(strings.ToLower(filter)) {
		if name, want, ok := strings.Cut(word, ":"); ok {
			if v, ok := properties[name]; ok {
				if !has(v, want) {
					return false
				}
				continue
			}
		}
		found := false
		for _, v := range properties {
			found = found || has(v, word)
		}
		if !found {
			return false
		}
	}
	return true
}

func diskWords(d desktop.DataDisk) map[string]string {
	return map[string]string{"name": d.Name, "project": d.Project, "zone": d.Zone, "type": d.Type + " " + diskType(d.Type),
		"status": d.Status + " " + diskState(d), "vm": strings.Join(d.Users, " ")}
}

// diskState is where a disk is attached, or what keeps it from being used.
func diskState(d desktop.DataDisk) string {
	switch {
	case d.StatusError != "":
		return "It could not be read: " + d.StatusError
	case d.Status == "UNKNOWN":
		return "Not found in Google Cloud"
	case d.Status == "CREATING":
		return "Being created"
	case d.Status == "RESTORING":
		return "Being restored"
	case d.Status == "DELETING":
		return "Being deleted"
	case d.Status == "FAILED":
		return "Google Cloud could not create it"
	case d.Status == "UNAVAILABLE":
		return "Not available"
	case len(d.Users) == 0:
		return "Not attached"
	case d.ReadOnly:
		return "Attached read only to " + strings.Join(d.Users, ", ")
	}
	return "Attached to " + strings.Join(d.Users, ", ")
}

// diskTrouble is whether diskState is something the user should look into.
func diskTrouble(d desktop.DataDisk) bool {
	return d.StatusError != "" || slices.Contains([]string{"UNKNOWN", "FAILED", "UNAVAILABLE"}, d.Status)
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
	if in.all+len(in.making) == 0 {
		return empty("no-data-disks", lucide.HardDrive, "No data disks yet",
			"A data disk keeps your files when a VM is destroyed, and can move from one VM to the next.",
			button("no-disks-new", "New disk…", lucide.Plus, fluidui.Default, func() { s.newDisk(false) }),
			button("no-disks-import", "Import…", lucide.Import, fluidui.Outline, func() { s.newDisk(true) }))
	}
	var rows, parts []el
	for _, w := range in.making {
		rows = append(rows, s.diskRow(desktop.DataDisk{Name: w.disk}, w))
	}
	for _, d := range in.disks {
		rows = append(rows, s.diskRow(d, in.busy[d.Name]))
	}
	if in.all >= filterFrom {
		parts = append(parts, fluidui.Input().ID("disks-filter").AccessibleName("Filter disks").Placeholder("Filter, such as zone:us-east1").
			BindValue(s.find).Fluid().MaxWidth(px(320)).OnChange(func(string) { s.post(s.render) }))
	}
	if len(rows) == 0 {
		parts = append(parts, text("disks-none", "No disk matches the filter.").Muted())
	} else {
		parts = append(parts, fluidui.FlexColumn(withRules("disks", rows)...).ID("disks-card").Fluid().
			Background(fluidui.Paint{Theme: fluidui.ColorCard}).Border(1, fluidui.Paint{Theme: fluidui.ColorBorder}).Radius(radiusCard).ClipContent())
	}
	width := pageWidth
	if in.wide {
		width = widePage
	}
	return scrollRegion("page", width, parts...)
}

// diskRow is a disk with what can be done to it, or with what is being done.
func (s *screen) diskRow(d desktop.DataDisk, work diskWork) el {
	id := "disk-" + d.Name // and a dot before the rest, which no name has
	lines := []el{text(id+".name", d.Name).Weight(500).Truncate()}
	if d.Zone != "" { // not known of one that is being made
		var facts []string
		if d.SizeGB != "" {
			facts = append(facts, d.SizeGB+" GB")
		}
		if d.Type != "" {
			facts = append(facts, diskType(d.Type))
		}
		lines = append(lines, small(id+".facts", strings.Join(append(facts, d.Zone, d.Project), " · ")).Truncate())
	}
	var actions []el
	if work.op != 0 {
		lines = append(lines, small(id+".where", work.say).Truncate())
		actions = append(actions,
			fluidui.NewSpinner().ID(id+".busy").Size(16, 16).NoShrink(),
			button(id+".log", "Show log", 0, fluidui.Ghost, func() { s.op[""] = work.op; s.go_(place{page: pageActivity}) }).
				AccessibleName("Show the log of what is done to "+d.Name),
			button(id+".cancel", "Cancel", 0, fluidui.Outline, func() { s.svc.Cancel(work.op) }).
				AccessibleName("Cancel what is done to "+d.Name).Disabled(work.cancelling))
	} else {
		state := small(id+".where", diskState(d))
		if diskTrouble(d) {
			state = fluidui.Text(diskState(d)).ID(id + ".where").FontSize(textSmall).Color(s.palette().bad)
		}
		if d.StatusError == "" { // an error is shown in full
			state = state.Truncate()
		}
		lines = append(lines, state)
		if attaches(d) {
			actions = append(actions, button(id+".attach", "Attach…", 0, fluidui.Outline, func() { s.attachDisk("", d.Name) }).AccessibleName("Attach "+d.Name))
		}
		if len(d.Users) > 0 {
			actions = append(actions, button(id+".detach", "Detach…", 0, fluidui.Outline, func() { s.detachDisk(d.Name, d.Users) }).AccessibleName("Detach "+d.Name))
		}
		actions = append(actions, menu(id+".menu", "More for "+d.Name, []fluidui.SelectOption{
			{Value: "resize", Label: "Make larger…"},
			{Kind: fluidui.MenuSeparator, Value: "sep"},
			{Value: "delete", Label: "Delete…", Variant: fluidui.Destructive, Disabled: len(d.Users) > 0},
		}, func(v string) {
			if v == "resize" {
				s.resizeDisk(d)
				return
			}
			s.deleteDisk(d.Name)
		}))
	}
	return row(id, append([]el{
		icon(id+".icon", lucide.HardDrive, 18, fluidui.ColorMutedForeground),
		fluidui.FlexColumn(lines...).ID(id + ".text").Gap(1).Grow(1).Basis(px(0)).MinWidth(px(0)),
	}, actions...)...).Padding(space3, space3+2)
}

// diskActions are what the palette offers on the disks page.
func (s *screen) diskActions() []action {
	var out []action
	for _, d := range s.state.Disks {
		busy := s.diskOp(d.Name) != nil
		add := func(name string, icon lucide.Icon, off bool, fn func()) {
			out = append(out, action{group: "Data disks", name: name, icon: icon, off: busy || off, do: fn})
		}
		add("Attach "+d.Name+"…", lucide.HardDrive, !attaches(d), func() { s.attachDisk("", d.Name) })
		add("Detach "+d.Name+"…", lucide.HardDrive, len(d.Users) == 0, func() { s.detachDisk(d.Name, d.Users) })
		add("Make "+d.Name+" larger…", lucide.HardDrive, false, func() { s.resizeDisk(d) })
		add("Delete "+d.Name+"…", lucide.Trash, len(d.Users) > 0, func() { s.deleteDisk(d.Name) })
	}
	return out
}

// deleteDisk starts deleting a disk, which asks for its name first.
func (s *screen) deleteDisk(name string) {
	s.start("Could not delete "+name, func() (int, error) { return s.svc.DeleteDisk(name) })
}
