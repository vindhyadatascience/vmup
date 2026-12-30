package desktop

import (
	"cmp"
	"slices"
	"strings"

	"github.com/vindhyadatascience/vmup/internal/core"
)

// TrayItem is a row of the tray menu. It has only text, since that is what the
// menus of all systems can show in the right colour.
type TrayItem struct {
	Label     string
	Separator bool
	Click     func()     // nil for a row that only informs or cannot be used now
	Items     []TrayItem // a submenu, if any
	VM        string     // the VM the submenu is about
}

// The shapes of a VM's status, which mean the same as those in the window.
const (
	shapeRunning  = "●"
	shapeChanging = "◐"
	shapeStopped  = "○"
	shapeOther    = "▲"
)

// The groups of VMs in the tray menu, in their order.
const (
	trayRunning = iota // or on the way there or back
	trayUnknown
	trayStopped
)

var trayGroups = [...]string{trayRunning: "Running", trayUnknown: "Status unknown", trayStopped: "Not running"}

// TrayMenu returns the rows of the tray menu that depend on st: the login if it
// is needed, a summary, a submenu for each VM, and stop all.
//
//wails:ignore
func (a *App) TrayMenu(st State) []TrayItem {
	var groups [len(trayGroups)][]TrayItem
	for _, vm := range st.VMs {
		g, item := a.trayVM(st, vm)
		groups[g] = append(groups[g], item)
	}
	titled := 0
	for _, g := range groups {
		if len(g) > 0 {
			titled++
		}
	}

	items := append(a.trayLogin(st), TrayItem{Label: TraySummary(st)})
	for i, g := range groups {
		if len(g) == 0 {
			continue
		}
		items = append(items, TrayItem{Separator: true})
		if titled > 1 {
			items = append(items, TrayItem{Label: trayGroups[i]})
		}
		items = append(items, g...)
	}
	if len(groups[trayRunning]) > 0 {
		stop := TrayItem{Label: "Stop All VMs…"}
		// It would be refused while anything else is done to a VM or disk.
		if !slices.ContainsFunc(st.Ops, func(o Op) bool { return o.Status == OpRunning && o.Login == "" }) {
			stop.Click = a.trayStart(a.StopAll)
		}
		items = append(items, TrayItem{Separator: true}, stop)
	}
	return items
}

// TraySummary says how many VMs are running and tunnels open.
func TraySummary(st State) string {
	switch {
	case !st.Loaded:
		return "Reading your VMs…"
	case len(st.VMs) == 0:
		return "No VMs"
	}
	tunnels := 0
	for _, vm := range st.VMs {
		tunnels += vm.tunnelsUp()
	}
	return count(st.Running(), "VM") + " running, " + count(tunnels, "tunnel") + " open"
}

// Running is how many VMs are running.
func (st State) Running() int {
	n := 0
	for _, vm := range st.VMs {
		if vm.State == VMRunning {
			n++
		}
	}
	return n
}

// trayStart is a click that starts an operation. The menu cannot say why that
// did not work, so the window comes up, which shows what is in the way.
func (a *App) trayStart(start func() (int, error)) func() {
	return func() {
		if _, err := start(); err != nil {
			a.show()
		}
	}
}

func (a *App) show() {
	if a.hooks.Show != nil {
		a.hooks.Show()
	}
}

// trayLogin is the row for what is missing before VMs can be used, if anything is.
func (a *App) trayLogin(st State) []TrayItem {
	if st.Preflight == nil || st.Preflight.Ready {
		return nil
	}
	for _, o := range st.Ops {
		if o.Status == OpRunning && o.Login != "" {
			return []TrayItem{{Label: shapeChanging + " Continue in your browser…"}, {Separator: true}}
		}
	}
	item := TrayItem{Label: shapeOther + " Set Up vmup…", Click: a.show}
	switch {
	case !st.Preflight.GCloudInstalled:
	case !st.Preflight.LoggedIn:
		item = TrayItem{Label: shapeOther + " Log in to Google Cloud…", Click: a.trayStart(func() (int, error) { return a.Login(core.AuthLogin) })}
	case !st.Preflight.ADC:
		item = TrayItem{Label: shapeOther + " Set Up Application Credentials…", Click: a.trayStart(func() (int, error) { return a.Login(core.AuthADC) })}
	}
	return []TrayItem{item, {Separator: true}}
}

// trayVM is the row of a VM, with a submenu of what can be done with it now, and
// the group it belongs to.
func (a *App) trayVM(st State, vm VM) (group int, item TrayItem) {
	var changing *Op
	asking, copying := false, false
	for i, o := range st.Ops {
		switch {
		case o.Status != OpRunning || o.VM != vm.Name && o.Title != stopAllTitle:
		case o.asking:
			asking = true
		case o.Copies:
			copying = true
		case changing == nil:
			changing = &st.Ops[i]
		}
	}

	shape, words := shapeOther, vm.statusWords()
	switch vm.State {
	case VMRunning:
		group, shape = trayRunning, shapeRunning
		if up := vm.tunnelsUp(); up > 0 {
			words += ", " + count(up, "tunnel")
		}
	case VMChanging:
		group, shape = trayRunning, shapeChanging
	case VMStopped:
		group, shape = trayStopped, shapeStopped
	default:
		group = trayUnknown
	}
	// Stop all keeps those from being used too that are not running.
	if changing != nil && (changing.VM != "" || vm.State == VMRunning) {
		first, _, _ := strings.Cut(changing.Title, " ")
		words = cmp.Or(trayDoing[first], "working…")
		switch first {
		case "Start", "Stop", "Create", "Update", "Destroy":
			group, shape = trayRunning, shapeChanging
		}
	}
	item = TrayItem{Label: shape + " " + vm.Name + ": " + words, VM: vm.Name}

	for _, p := range vm.Ports {
		if p.URL == "" {
			continue
		}
		label := "Browse localhost:" + p.Local
		if p.Label != "" {
			label = "Browse " + p.Label + " (localhost:" + p.Local + ")"
		}
		item.Items = append(item.Items, TrayItem{Label: label, Click: func() {
			if a.OpenTunnel(vm.Name, p.Local) != nil {
				a.show()
			}
		}})
	}
	if asking {
		item.Items = append(item.Items, TrayItem{Label: "Answer the Question…", Click: a.show})
		return group, item
	}
	add := func(label string, usable bool, start func(string) (int, error)) {
		it := TrayItem{Label: label}
		if usable {
			it.Click = a.trayStart(func() (int, error) { return start(vm.Name) })
		}
		item.Items = append(item.Items, it)
	}
	idle := changing == nil
	up := vm.tunnelsUp()
	switch {
	case up > 0:
		add("Close All Tunnels", idle, a.StopTunnels)
	case vm.State == VMRunning && len(vm.Ports) > 0:
		add("Open All Tunnels", idle, a.StartTunnels)
	}
	switch vm.State {
	case VMRunning:
		add("Stop VM…", idle && !copying, a.StopVM)
	case VMStopped:
		add("Start VM", idle && !copying, a.StartVM)
	case VMUnknown:
		item.Items = append(item.Items, TrayItem{Label: "Check Again", Click: a.Refresh})
	}
	if len(item.Items) == 0 {
		item.Items = []TrayItem{{Label: "Wait until it is done"}}
	}
	return group, item
}

// trayDoing is what an operation does to a VM, by the first word of its title.
var trayDoing = map[string]string{
	"Start": "starting…", "Stop": "stopping…", "Create": "being created…", "Update": "updating…", "Destroy": "being destroyed…",
	"Attach": "attaching a disk…", "Detach": "detaching a disk…", "Open": "opening tunnels…", "Close": "closing tunnels…",
}

// statusWords are what Compute Engine's status means.
func (vm VM) statusWords() string {
	switch vm.Status {
	case "RUNNING":
		return "running"
	case "TERMINATED", "STOPPED":
		return "stopped"
	case "SUSPENDED":
		return "suspended"
	case "PROVISIONING", "STAGING":
		return "starting…"
	case "STOPPING", "PENDING_STOP":
		return "stopping…"
	case "SUSPENDING":
		return "suspending…"
	case "REPAIRING":
		return "being repaired…"
	}
	return "status unknown"
}

// SameTray reports whether two menus look the same. Rows that do have the same
// effect, so one can stand in for the other.
func SameTray(a, b []TrayItem) bool {
	return slices.EqualFunc(a, b, func(a, b TrayItem) bool {
		return a.Label == b.Label && a.Separator == b.Separator && a.VM == b.VM &&
			(a.Click == nil) == (b.Click == nil) && SameTray(a.Items, b.Items)
	})
}
