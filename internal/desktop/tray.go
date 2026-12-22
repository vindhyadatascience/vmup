package desktop

import "strings"

// TrayItem is a row of the tray menu.
type TrayItem struct {
	Label     string
	Separator bool
	Click     func()     // nil for a row that only informs
	Items     []TrayItem // a submenu, if any
}

// TrayMenu returns the rows of the tray menu that depend on st: a summary, a
// submenu for each VM that is running or has tunnels, and stop all.
//
//wails:ignore
func (a *App) TrayMenu(st State) []TrayItem {
	running, tunnels := 0, 0
	var vms []TrayItem
	for _, vm := range st.VMs {
		up := vm.tunnelsUp()
		tunnels += up
		if vm.State == VMRunning {
			running++
		}
		if vm.State == VMRunning || up > 0 {
			vms = append(vms, TrayItem{Label: vm.Name, Items: a.trayVM(st, vm)})
		}
	}

	summary := "Checking VMs…"
	switch {
	case st.Loaded && len(st.VMs) == 0:
		summary = "No VMs"
	case st.Loaded:
		summary = count(running, "VM") + " running, " + count(tunnels, "tunnel") + " open"
	}
	items := []TrayItem{{Label: summary}}
	if len(vms) > 0 {
		items = append(items, TrayItem{Separator: true})
		items = append(items, vms...)
		items = append(items, TrayItem{Separator: true},
			TrayItem{Label: "Stop All VMs…", Click: func() { _, _ = a.StopAll() }})
	}
	return items
}

func (a *App) trayVM(st State, vm VM) []TrayItem {
	for _, op := range st.Ops {
		if op.Status == OpRunning && !op.Copies && (op.VM == vm.Name || op.Title == stopAllTitle) {
			return []TrayItem{{Label: op.Title + "…"}}
		}
	}
	items := []TrayItem{{Label: statusLabel(vm)}}
	for _, p := range vm.Ports {
		if p.URL != "" {
			items = append(items, TrayItem{
				Label: "Open localhost:" + p.Local,
				Click: func() { _ = a.OpenTunnel(vm.Name, p.Local) },
			})
		}
	}
	items = append(items, TrayItem{Separator: true})
	if up := vm.tunnelsUp(); up > 0 {
		items = append(items, TrayItem{Label: "Close Tunnels", Click: func() { _, _ = a.StopTunnels(vm.Name) }})
	} else if len(vm.Ports) > 0 {
		items = append(items, TrayItem{Label: "Open Tunnels", Click: func() { _, _ = a.StartTunnels(vm.Name) }})
	}
	if vm.State == VMRunning {
		items = append(items, TrayItem{Label: "Stop VM", Click: func() { _, _ = a.QuickStopVM(vm.Name) }})
	}
	return items
}

func statusLabel(vm VM) string {
	s := strings.ToLower(strings.ReplaceAll(vm.Status, "_", " "))
	if s == "" {
		s = "unknown"
	}
	return strings.ToUpper(s[:1]) + s[1:] + ", " + vm.MachineType
}

// SameTray reports whether two menus look the same. Rows that do have the same
// effect, so one can stand in for the other.
func SameTray(a, b []TrayItem) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Label != b[i].Label || a[i].Separator != b[i].Separator ||
			(a[i].Click == nil) != (b[i].Click == nil) || !SameTray(a[i].Items, b[i].Items) {
			return false
		}
	}
	return true
}
