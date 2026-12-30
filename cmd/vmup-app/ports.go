//go:build !linux || desktop

package main

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"

	"github.com/vindhyadatascience/vmup/internal/config"
	"github.com/vindhyadatascience/vmup/internal/core"
	"github.com/vindhyadatascience/vmup/internal/desktop"
)

// portRow is a port of the VM being made or edited: a tunnel from local, on this
// computer, to remote on the VM.
type portRow struct {
	id                                  int
	local, remote, label                *fluidui.Property[string]
	problem                             *fluidui.Property[string]
	localWrong, remoteWrong, labelWrong bool
}

// usualPorts are offered below the rows.
var usualPorts = []struct{ port, name string }{{"8787", "RStudio"}, {"8888", "Jupyter"}}

func (f *vmForm) addPort(local, remote, label string) *portRow {
	f.lastPort++
	r := &portRow{id: f.lastPort, local: fluidui.NewProperty(local), remote: fluidui.NewProperty(remote), label: fluidui.NewProperty(label), problem: fluidui.NewProperty("")}
	f.ports = append(f.ports, r)
	return r
}

func (f *vmForm) setPorts(mapping, labels string) {
	f.ports = nil
	cfg := config.Config{PortMapping: mapping, PortLabels: labels}
	names := cfg.PortNames()
	for _, p := range cfg.PortMappings() {
		local := strings.TrimSpace(p.Local)
		f.addPort(local, strings.TrimSpace(p.Remote), names[local])
	}
}

// values are what the row says. The port on the VM is the same as the local one if
// it is left empty. A row with nothing in it says nothing.
func (r *portRow) values() (local, remote, label string, blank bool) {
	local, remote, label = strings.TrimSpace(r.local.Get()), strings.TrimSpace(r.remote.Get()), strings.TrimSpace(r.label.Get())
	return local, cmp.Or(remote, local), label, local == "" && remote == "" && label == ""
}

// portConfig is what the rows say, as desktop.VMConfig has it.
func (f *vmForm) portConfig() (mapping, labels string) {
	var ports, names []string
	for _, r := range f.ports {
		local, remote, label, blank := r.values()
		if blank {
			continue
		}
		ports = append(ports, local+":"+remote)
		if label != "" {
			names = append(names, local+":"+label)
		}
	}
	return strings.Join(ports, ","), strings.Join(names, ",")
}

// checkPorts says at each row what is wrong with it, and returns the first field
// that is, or "".
func (f *vmForm) checkPorts() string {
	first := ""
	used := map[string]bool{}
	for _, r := range f.ports {
		local, remote, label, blank := r.values()
		problem := ""
		r.localWrong, r.remoteWrong, r.labelWrong = false, false, false
		wrong := func(which *bool, field, say string) {
			*which = true
			problem = cmp.Or(problem, say)
			first = cmp.Or(first, r.field(field))
		}
		valid := func(port string) bool { return core.CheckPortMapping(port+":"+port) == nil && port != "" }
		if !blank {
			switch {
			case !valid(local):
				wrong(&r.localWrong, "local", "A port is a number from 1 to 65535.")
			case used[number(local)]:
				wrong(&r.localWrong, "local", "Local port "+local+" is in use by another row. Choose a different one, such as "+f.freePort(local)+".")
			}
			if strings.TrimSpace(r.remote.Get()) != "" && !valid(remote) {
				wrong(&r.remoteWrong, "remote", "A port is a number from 1 to 65535.")
			}
			if label != "" && core.CheckPortLabels("1:"+label) != nil {
				wrong(&r.labelWrong, "label", "A label has up to 40 characters and none of , : \" \\ $ %.")
			}
			used[number(local)] = true
		}
		r.problem.Set(problem)
	}
	return first
}

// number is a port without leading zeros.
func number(port string) string { return strings.TrimLeft(port, "0") }

func (r *portRow) field(name string) string { return fmt.Sprint("form-port-", r.id, "-", name) }

// freePort is the first local port from the given one that no row has.
func (f *vmForm) freePort(from string) string {
	n, _ := strconv.Atoi(from)
	for ; n < 65535; n++ {
		if !slices.ContainsFunc(f.ports, func(r *portRow) bool { return number(strings.TrimSpace(r.local.Get())) == strconv.Itoa(n) }) {
			break
		}
	}
	return strconv.Itoa(n)
}

// has is whether a row leads to that port of the VM.
func (f *vmForm) has(port string) bool {
	return slices.ContainsFunc(f.ports, func(r *portRow) bool { _, remote, _, _ := r.values(); return number(remote) == port })
}

// offered names the usual ports that no row has.
func (f *vmForm) offered() string {
	out := ""
	for _, u := range usualPorts {
		if !f.has(u.port) {
			out += u.name + " "
		}
	}
	return out
}

func (s *screen) portFields(f *vmForm) []el {
	cell := func(e el, grow float64) el { return e.Basis(px(0)).Grow(grow).MinWidth(px(0)) }
	out := []el{s.fieldProblem("form-ports-problem", f.problems["form-ports"])}
	if len(f.ports) == 0 {
		out = append(out, text("form-ports-none", "No tunnels. Add the ports of what runs on the VM to use it from this computer.").Muted().Fluid())
	} else {
		var rows []el
		rows = append(rows, fluidui.FlexRow(
			cell(small("form-ports-local", "Local port"), 2), cell(small("form-ports-remote", "Port on the VM"), 2), cell(small("form-ports-label", "Label"), 3),
			fluidui.FlexRow().ID("form-ports-end").Width(px(28)).NoShrink(),
		).ID("form-ports-names").Gap(space2).Fluid())
		for i, r := range f.ports {
			input := func(field, name string, p *fluidui.Property[string], wrong *bool) el {
				return described(fluidui.Input().ID(r.field(field)).AccessibleName(fmt.Sprintf("%s, row %d", name, i+1)), r.field("problem"), r.field("also"), "form-ports-problem").BindValue(p).Invalid(*wrong).Fluid().OnChange(func(string) {
					r.localWrong, r.remoteWrong, r.labelWrong = false, false, false
					r.problem.Set("")
					s.mend(f.problems["form-ports"])
					s.post(s.render)
				})
			}
			also := []el{s.fieldProblem(r.field("problem"), r.problem)}
			if vm := s.alsoUses(f, r); vm != "" {
				also = append(also, fluidui.Text("The VM "+vm+" uses this local port too. Only one of the two can be open at a time.").ID(r.field("also")).
					FontSize(textSmall).Color(s.palette().warn).Fluid().BindVisible(fluidui.Computed(r.problem, func(t string) bool { return t == "" })))
			}
			rows = append(rows, fluidui.FlexColumn(append([]el{
				fluidui.FlexRow(
					cell(input("local", "Local port", r.local, &r.localWrong), 2),
					cell(input("remote", "Port on the VM", r.remote, &r.remoteWrong).Placeholder("The same"), 2),
					cell(input("label", "Label", r.label, &r.labelWrong).Placeholder("Optional"), 3),
					iconButton(r.field("remove"), fmt.Sprintf("Remove row %d", i+1), lucide.X, func() { s.post(func() { s.removePort(f, r) }) }),
				).ID(r.field("row")).Align(fluidui.AlignCenter).Gap(space2).Fluid(),
			}, also...)...).ID(r.field("box")).Gap(space1).Fluid())
		}
		out = append(out, fluidui.FlexColumn(rows...).ID("form-ports-rows").Gap(space2).Fluid())
	}
	add := []el{button("form-port-add", "Add port", lucide.Plus, fluidui.Outline, func() { s.post(func() { s.addPort(f, "", "", "") }) })}
	for _, u := range usualPorts {
		if !f.has(u.port) {
			add = append(add, button("form-port-add-"+u.port, u.name+" ("+u.port+")", lucide.Plus, fluidui.Ghost, func() {
				s.post(func() { s.addPort(f, f.freePort(u.port), u.port, u.name) })
			}))
		}
	}
	return append(out,
		fluidui.FlexRow(add...).ID("form-ports-add").Gap(space2).Wrap().Fluid(),
		small("form-ports-hint", "A tunnel leads from localhost on this computer to each port of the VM.").Fluid())
}

// alsoUses is another VM with a tunnel from the local port of a row, or "".
func (s *screen) alsoUses(f *vmForm, r *portRow) string {
	local, _, _, _ := r.values()
	for _, vm := range s.machines() {
		if vm.Name != f.edit && slices.ContainsFunc(vm.Ports, func(p desktop.Port) bool { return local != "" && p.Local == number(local) }) {
			return vm.Name
		}
	}
	return ""
}

// addPort adds a row and puts the keyboard where something is to be typed.
func (s *screen) addPort(f *vmForm, local, remote, label string) {
	r := f.addPort(local, remote, label)
	s.render()
	if local == "" {
		s.ui.FocusWidget(r.field("local"))
	}
	s.ui.Reveal("form-port-add")
}

func (s *screen) removePort(f *vmForm, r *portRow) {
	i := slices.Index(f.ports, r)
	if i < 0 {
		return
	}
	f.ports = slices.Delete(f.ports, i, i+1)
	s.render()
	// The keyboard goes on from the row that took its place.
	next := "form-port-add"
	if i < len(f.ports) {
		next = f.ports[i].field("remove")
	}
	s.ui.RestoreFocus(next)
}

// describePorts lists ports for the review, one to a line.
func describePorts(mapping, labels string) string {
	cfg := config.Config{PortMapping: mapping, PortLabels: labels}
	names := cfg.PortNames()
	var out []string
	for _, p := range cfg.PortMappings() {
		line := "localhost:" + p.Local
		if p.Remote != p.Local {
			line += " to port " + p.Remote
		}
		if name := names[p.Local]; name != "" {
			line += ", " + name
		}
		out = append(out, line)
	}
	return cmp.Or(strings.Join(out, "\n"), "none")
}
