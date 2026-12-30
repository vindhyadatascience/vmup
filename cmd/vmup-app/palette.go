//go:build !linux || desktop

package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"

	"github.com/vindhyadatascience/vmup/internal/core"
	"github.com/vindhyadatascience/vmup/internal/desktop"
)

// action is something the command palette can do.
type action struct {
	group, name, shortcut, words string
	icon                         lucide.Icon
	off                          bool // not now
	do                           func()
}

// actions is all the palette offers here: first what the page shown is about.
func (s *screen) actions() []action {
	var out []action
	here := s.vm(s.at.vm)
	for _, vm := range s.state.VMs {
		if here == nil || vm.Name != here.Name {
			continue
		}
		busy, run := s.changing(vm.Name) != nil, vm.State == desktop.VMRunning
		name := vm.Name
		add := func(do, shortcut string, icon lucide.Icon, off bool, fn func()) {
			out = append(out, action{group: name, name: do, shortcut: shortcut, icon: icon, off: off, do: fn})
		}
		if run {
			for _, p := range vm.Ports {
				if p.URL != "" {
					add("Open localhost:"+p.Local+" in the browser", "", lucide.ExternalLink, false, func() {
						s.do("Could not open the browser", func() error { return s.svc.OpenTunnel(name, p.Local) })
					})
					out[len(out)-1].words = "browse web " + p.Label + " " + services[p.Remote]
				}
			}
			add("New terminal", keys("T"), lucide.SquareTerminal, false, func() { s.openTerminal(name) })
			up := tunnelsUp(vm)
			add("Open all tunnels", "", lucide.Plug, busy || up == len(vm.Ports), func() {
				s.start("Could not open the tunnels", func() (int, error) { return s.svc.StartTunnels(name) })
			})
			add("Close all tunnels", "", lucide.Unplug, busy || up == 0, func() {
				s.start("Could not close the tunnels", func() (int, error) { return s.svc.StopTunnels(name) })
			})
			add("Copy files", "", lucide.FolderOpen, false, func() { s.go_(place{pageMachine, name, tabFiles}) })
			add("Stop…", "", lucide.Square, busy, func() { s.start("Could not stop "+name, func() (int, error) { return s.svc.StopVM(name) }) })
		} else {
			add("Start", "", lucide.Play, busy || vm.State == desktop.VMChanging, func() {
				s.start("Could not start "+name, func() (int, error) { return s.svc.StartVM(name) })
			})
		}
		add("Attach disk…", "", lucide.HardDrive, busy || !run, func() { s.attachDisk(name, "") })
		add("Detach disk…", "", lucide.HardDrive, busy || len(vm.Disks) == 0, func() { s.detachFrom(name) })
		add("Edit…", "", lucide.Pencil, busy, func() { s.openForm(name) })
		if run {
			for _, t := range s.state.Settings.Terminals {
				add("Open in "+t.Name, "", lucide.SquareTerminal, false, func() {
					s.do("Could not open "+t.Name, func() error { return s.svc.OpenSSH(name, t.ID) })
				})
				out[len(out)-1].words = "ssh"
			}
		}
		add("Destroy…", "", lucide.Trash, busy, func() { s.start("Could not destroy "+name, func() (int, error) { return s.svc.DestroyVM(name) }) })
	}
	if s.at.page == pageDisks {
		out = append(out, s.diskActions()...)
	}
	for i, vm := range s.machines() {
		shortcut := ""
		if i < 9 {
			shortcut = keys(strconv.Itoa(i + 1))
		}
		out = append(out, action{group: "Go to", name: vm.Name, words: vmWords(vm), shortcut: shortcut, icon: lucide.Server,
			do: func() { s.go_(place{page: pageMachine, vm: vm.Name}) }})
	}
	page := func(name, shortcut string, icon lucide.Icon, to string) {
		out = append(out, action{group: "Go to", name: name, shortcut: shortcut, icon: icon, do: func() { s.go_(place{page: to}) }})
	}
	out = append(out, action{group: "Go to", name: "This computer", words: "local shell terminal", icon: lucide.Laptop, do: s.openLocal})
	page("Data disks", "", lucide.HardDrive, pageDisks)
	page("Activity", "", lucide.Activity, pageActivity)
	page("Settings", keys(","), lucide.Settings, pageSettings)
	any := func(name, shortcut, words string, icon lucide.Icon, off bool, fn func()) {
		out = append(out, action{group: "Anywhere", name: name, shortcut: shortcut, words: words, icon: icon, off: off, do: fn})
	}
	any("New VM…", keys("N"), "create machine", lucide.Plus, false, func() { s.openForm("") })
	any("New data disk…", "", "create", lucide.HardDrive, false, func() { s.newDisk(false) })
	any("Import a data disk…", "", "", lucide.Import, false, func() { s.newDisk(true) })
	any("Refresh", keys("R"), "reload", lucide.RefreshCw, s.state.Refreshing, s.svc.Refresh)
	any("Stop all VMs…", "", "", lucide.Square, len(s.state.VMs) == 0, func() { s.start("Could not stop the VMs", s.svc.StopAll) })
	any("Log in to Google Cloud", "", "gcloud account", lucide.LogIn, s.login() != nil, func() {
		s.start("Could not log in", func() (int, error) { return s.svc.Login(core.AuthLogin) })
	})
	any("Find in the terminal", keys("F"), "search text output", lucide.Search, s.term() == 0, func() { s.openFind() })
	any("Keyboard shortcuts", keys("/"), "help keys", lucide.Keyboard, false, s.showShortcuts)
	return out
}

// vmWords are what a VM is found by apart from its name.
func vmWords(vm desktop.VM) string {
	words := []string{"vm", "machine", statusWord(vm), vm.MachineType, vm.Zone, vm.Project}
	for _, d := range vm.Disks {
		words = append(words, d.Name)
	}
	return strings.Join(words, " ")
}

func (s *screen) openPalette() {
	if s.needsSetup() || s.state.Question != nil {
		return
	}
	all := s.actions()
	var groups []fluidui.CommandGroup
	var items []fluidui.CommandItem
	for i, a := range all {
		if a.off {
			continue
		}
		if !slices.ContainsFunc(groups, func(g fluidui.CommandGroup) bool { return g.ID == a.group }) {
			groups = append(groups, fluidui.CommandGroup{ID: a.group, Heading: a.group})
		}
		id := "do-" + strconv.Itoa(i)
		items = append(items, fluidui.CommandItem{ID: id, Text: a.name, Value: a.name + " " + id, Group: a.group, Shortcut: a.shortcut,
			Icons: fluidui.IconSlots{Leading: a.icon}, Keywords: strings.Fields(a.group + " " + a.words)})
	}
	group := func(id string) string {
		i, _ := strconv.Atoi(strings.TrimPrefix(id, "do-"))
		return all[i].group
	}
	height := func(ids []string) float64 { return paletteInput + paletteList(ids, group) }
	var ids []string
	for _, item := range items {
		ids = append(ids, item.ID)
	}
	s.showDialog(fluidui.Dialog(fluidui.NewCommand(fluidui.CommandProps{
		Options: fluidui.CommandOptions{Items: items, Groups: groups, Placeholder: "Search VMs and commands", EmptyText: "Nothing is called that.", Loop: true},
		OnChange: func(st fluidui.CommandState) {
			if w, ok := s.ui.Lookup("palette"); ok && w.Flex != nil {
				w.Flex.Height = px(height(st.VisibleIDs))
			}
		},
		OnSelect: func(sel fluidui.CommandSelection) {
			i, err := strconv.Atoi(strings.TrimPrefix(sel.ID, "do-"))
			if err != nil || i >= len(all) {
				return
			}
			s.post(func() { s.closeDialog(); all[i].do() })
		},
	}).ID("palette").Fluid().Height(px(height(ids)))).AccessibleName("Search or run a command").HideClose().Width(px(540)))
	s.ui.FocusWidget("palette::input")
}

// The toolkit's sizes in a command palette, whose list is at most paletteMost high.
const (
	paletteInput = 36.0
	paletteMost  = 300.0
	paletteTitle = 28.0
	paletteItem  = 32.0
	paletteGap   = 4.0 // above and below a group
)

// paletteList is how high to make the palette's list of the given actions. One that
// does not fit is cut off in the middle of an action, which shows that there is
// more. Otherwise a group's title could be the last thing in sight, with
// nothing under it.
func paletteList(ids []string, group func(id string) string) float64 {
	y, cut, last := 0.0, paletteMost, ""
	for i, id := range ids {
		if g := group(id); i == 0 || g != last {
			if i > 0 {
				y += paletteGap
			}
			y, last = y+paletteGap+paletteTitle, g
		}
		if middle := y + paletteItem/2 + 2; middle <= paletteMost {
			cut = middle
		}
		y += paletteItem
	}
	if y+paletteGap <= paletteMost {
		return paletteMost
	}
	return cut
}

// shortcuts is what the keyboard can do, for the list of it.
func shortcuts() [][2]string {
	return [][2]string{
		{"Search or run a command", keys("K")},
		{"New VM", keys("N")},
		{"New terminal", keys("T")},
		{"Close the terminal", keys("W")},
		{"Find in the terminal", keys("F")},
		{"Previous or next tab", shiftKeys("[") + "  " + shiftKeys("]")},
		{"Go to a VM", keys("1") + " … " + keys("9")},
		{"Only the terminal", shiftKeys("F")},
		{"Refresh", keys("R")},
		{"Settings", keys(",")},
	}
}

func (s *screen) showShortcuts() {
	var rows []el
	for i, k := range shortcuts() {
		id := "key-" + strconv.Itoa(i)
		rows = append(rows, row(id, text(id+"-what", k[0]).Grow(1), small(id+"-keys", k[1]).Weight(500)).MinHeight(px(34)).Padding(4, space3))
	}
	s.openDialog("Keyboard shortcuts", "", 400,
		fluidui.FlexColumn(withRules("keys", rows)...).ID("keys").Fluid().Border(1, fluidui.Paint{Theme: fluidui.ColorBorder}).Radius(radiusCard),
		fluidui.FlexRow(button("keys-close", "Close", 0, fluidui.Outline, func() { s.post(s.closeDialog) })).ID("dialog-footer"))
}

// shortcut runs the app's keyboard shortcuts, from wherever the focus is.
func (s *screen) shortcut(key fluidui.Key, m fluidui.Modifiers) bool {
	pressed, shift := command(m)
	k := strings.ToLower(string(key))
	if !pressed || s.dialog != "" || s.state.Question != nil || s.needsSetup() && k != "," { // a data folder elsewhere may have the VMs
		return false
	}
	if shift {
		switch k {
		case "f":
			s.toggleZen()
		case "[", "{":
			s.nextTab(-1)
		case "]", "}":
			s.nextTab(1)
		default:
			return false
		}
		return true
	}
	switch k {
	case "k":
		s.openPalette()
	case "n":
		s.openForm("")
	case "t":
		if vm := s.vm(s.at.vm); s.at.page == pageMachine && (vm == nil || vm.State == desktop.VMRunning) {
			s.openTerminal(s.at.vm)
		}
	case "w":
		if id := s.typing(); id != 0 {
			s.svc.CloseTerminal(id)
			return true
		}
		return false // closes the window
	case "f":
		return s.openFind()
	case "r":
		s.svc.Refresh()
	case ",":
		s.go_(place{page: pageSettings})
	case "/":
		s.showShortcuts()
	default:
		n, err := strconv.Atoi(k)
		if err != nil || n < 1 || n > len(s.state.VMs) {
			return false
		}
		s.go_(place{page: pageMachine, vm: s.machines()[n-1].Name})
	}
	return true
}

// typing is the terminal that the keyboard is for: the one of the tab, or the one
// below the overview if it has the focus.
func (s *screen) typing() int {
	if id := s.at.term(); id != 0 {
		return id
	}
	for _, id := range s.shown() {
		if s.ui.Focused() == fmt.Sprint("term-", id) {
			return id
		}
	}
	return 0
}

// nextTab goes to the tab by places further, around the end.
func (s *screen) nextTab(by int) {
	if s.at.page != pageMachine {
		return
	}
	var tabs []string
	if s.at.vm != "" {
		tabs = []string{tabOverview, tabFiles, tabActivity}
	}
	for _, t := range s.sessions(s.at.vm) {
		tabs = append(tabs, strconv.Itoa(t.ID))
	}
	if i := slices.Index(tabs, s.at.tab); i >= 0 {
		s.go_(place{pageMachine, s.at.vm, tabs[(i+by+len(tabs))%len(tabs)]})
	}
}
