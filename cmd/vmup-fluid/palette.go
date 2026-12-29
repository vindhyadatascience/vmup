//go:build !linux || desktop

package main

import (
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
				}
			}
			add("New terminal", keys("T"), lucide.SquareTerminal, false, func() { s.openTerminal(name) })
			add("Open tunnels", "", lucide.Plug, busy, func() {
				s.start("Could not open the tunnels", func() (int, error) { return s.svc.StartTunnels(name) })
			})
			add("Copy files", "", lucide.FolderOpen, false, func() { s.go_(place{pageMachine, name, tabFiles}) })
			add("Stop…", "", lucide.Square, busy, func() { s.start("Could not stop "+name, func() (int, error) { return s.svc.StopVM(name) }) })
		} else {
			add("Start", "", lucide.Play, busy || vm.State == desktop.VMChanging, func() {
				s.start("Could not start "+name, func() (int, error) { return s.svc.StartVM(name) })
			})
		}
		add("Edit…", "", lucide.Pencil, busy, func() { s.openForm(name) })
		add("Destroy…", "", lucide.Trash, busy, func() { s.start("Could not destroy "+name, func() (int, error) { return s.svc.DestroyVM(name) }) })
	}
	for i, vm := range s.state.VMs {
		shortcut := ""
		if i < 9 {
			shortcut = keys(strconv.Itoa(i + 1))
		}
		out = append(out, action{group: "Go to", name: vm.Name, words: "vm machine " + statusWord(vm), shortcut: shortcut, icon: lucide.Server,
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
	any("Keyboard shortcuts", keys("/"), "help keys", lucide.Keyboard, false, s.showShortcuts)
	return out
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
	s.showDialog(fluidui.Dialog(fluidui.NewCommand(fluidui.CommandProps{
		Options: fluidui.CommandOptions{Items: items, Groups: groups, Placeholder: "Search VMs and commands", EmptyText: "Nothing is called that.", Loop: true},
		OnSelect: func(sel fluidui.CommandSelection) {
			i, err := strconv.Atoi(strings.TrimPrefix(sel.ID, "do-"))
			if err != nil || i >= len(all) {
				return
			}
			s.post(func() { s.closeDialog(); all[i].do() })
		},
	}).ID("palette").Fluid().Height(px(336))).AccessibleName("Search or run a command").HideClose().Width(px(540)))
	s.ui.FocusWidget("palette::input")
}

// shortcuts is what the keyboard can do, for the list of it.
func shortcuts() [][2]string {
	return [][2]string{
		{"Search or run a command", keys("K")},
		{"New VM", keys("N")},
		{"New terminal", keys("T")},
		{"Close the terminal", keys("W")},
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
	if !pressed || s.dialog != "" || s.state.Question != nil || s.needsSetup() {
		return false
	}
	k := strings.ToLower(string(key))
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
		if id := s.at.term(); id != 0 {
			s.svc.CloseTerminal(id)
			return true
		}
		return false // closes the window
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
		s.go_(place{page: pageMachine, vm: s.state.VMs[n-1].Name})
	}
	return true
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
