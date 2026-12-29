//go:build !linux || desktop

package main

import (
	"cmp"
	"fmt"
	"image/color"
	"runtime"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"

	"github.com/vindhyadatascience/vmup/internal/desktop"
)

// rowHeight is the height of a row with two lines.
const rowHeight = 44.0

type sidebarInputs struct {
	at         place
	loaded     bool
	refreshing bool
	compact    bool
	hidden     bool
	vms        []sidebarVM
	local      int
	disks      int
	busy       int
	failed     bool
}

type sidebarVM struct {
	name, detail string
	state        desktop.VMState
	terminals    int
	failed       bool
}

// renderSidebar draws the VMs, which are what the app is about, and below them
// the way to everything else.
func (s *screen) renderSidebar() {
	in := sidebarInputs{at: s.at, loaded: s.state.Loaded, refreshing: s.state.Refreshing, compact: s.compact(),
		local: len(s.sessions("")), disks: len(s.state.Disks)}
	in.at.tab = ""
	for _, vm := range s.state.VMs {
		in.vms = append(in.vms, s.sidebarVM(vm))
	}
	for _, o := range s.state.Ops {
		if o.Status == desktop.OpRunning && !s.asking(o) {
			in.busy++
		}
		in.failed = in.failed || o.Status == desktop.OpFailed && !s.dismissed[o.ID]
	}
	s.region("sidebar", in, func() el { return s.sidebar(in) })
}

// doing is an operation's title as what is going on, by its first word.
var doing = map[string]string{
	"Start": "Starting…", "Stop": "Stopping…", "Create": "Being created…", "Update": "Updating…", "Destroy": "Being destroyed…",
	"Attach": "Attaching a disk…", "Detach": "Detaching a disk…", "Open": "Opening tunnels…",
}

// status is a VM's status with what vmup is doing to it, which it knows sooner.
func (s *screen) status(vm desktop.VM) (desktop.VMState, string) {
	o := s.changing(vm.Name)
	if o == nil {
		return vm.State, statusWord(vm)
	}
	first, _, _ := strings.Cut(o.Title, " ")
	switch first {
	case "Start", "Stop", "Create", "Update", "Destroy":
		return desktop.VMChanging, doing[first]
	}
	return vm.State, cmp.Or(doing[first], "Working…")
}

func (s *screen) sidebarVM(vm desktop.VM) sidebarVM {
	state, detail := s.status(vm)
	out := sidebarVM{name: vm.Name, state: state, terminals: len(s.sessions(vm.Name))}
	if s.changing(vm.Name) != nil {
		out.detail = detail
		return out
	}
	if o := s.failure(vm.Name); o != nil {
		first, _, _ := strings.Cut(o.Title, " ")
		out.detail, out.failed = first+" failed", true
		return out
	}
	up := 0
	for _, p := range vm.Ports {
		if p.Up {
			up++
		}
	}
	if up > 0 {
		detail += " · " + plural(up, "tunnel")
	}
	out.detail = detail
	return out
}

// failure is the newest operation on a VM if it failed and the user has not
// dismissed that, or nil.
func (s *screen) failure(vm string) *desktop.Op {
	for i, o := range s.state.Ops {
		if o.VM == vm && !s.asking(o) {
			if (o.Status == desktop.OpFailed || o.Status == desktop.OpPartial) && !s.dismissed[o.ID] {
				return &s.state.Ops[i]
			}
			return nil
		}
	}
	return nil
}

// count is a number, or nothing for none.
func count(n int) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprint(n)
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

func (s *screen) sidebar(in sidebarInputs) el {
	width := sidebarWidth
	if in.compact {
		width = sidebarNarrow
	}
	var refresh el
	if in.refreshing {
		refresh = fluidui.FlexRow(fluidui.NewSpinner().ID("refreshing-spinner").Size(16, 16)).ID("refreshing").Size(28, 28).Center().NoShrink()
	} else {
		refresh = iconButton("refresh", "Refresh ("+keys("R")+")", lucide.RefreshCw, s.svc.Refresh)
	}
	// The top is where macOS puts the window's buttons.
	top := fluidui.FlexRow(spacer("top-gap"), refresh).ID("sidebar-top").Align(fluidui.AlignCenter).
		Height(px(headerHeight)).NoShrink().Fluid().Padding(0, space2).WindowDrag()

	search := fluidui.Button("").ID("search").Variant(fluidui.Outline).AccessibleName("Search or run a command").Fluid().NoShrink().
		OnClick(s.openPalette)
	search.Widget.PaintControl = func(r *fluidui.Renderer, w *fluidui.Widget, st fluidui.ControlState) bool {
		b, t := w.Bounds, r.Theme
		fill := t.Card
		if st.Hovered {
			fill = t.Muted
		}
		r.Fill(b, radiusRow, fill)
		r.Border(b, radiusRow, 1, t.Border)
		if st.Focused {
			focusRing(r, b, radiusRow)
		}
		_ = r.DrawIcon(fluidui.Rect{X: b.X + 9, Y: b.Y + (b.H-14)/2, W: 14, H: 14}, lucide.Search, fluidui.IconOptions{Color: t.MutedForeground})
		hint := keys("K")
		hw := textWidth(r, hint, textSmall, 400)
		label(r, fluidui.Rect{X: b.X + 31, Y: b.Y, W: b.W - 31 - hw - 16, H: b.H}, "Search", textBody, 400, t.MutedForeground)
		label(r, fluidui.Rect{X: b.X + b.W - hw - 9, Y: b.Y, W: hw + 2, H: b.H}, hint, textSmall, 400, t.MutedForeground)
		return true
	}

	head := fluidui.FlexRow(
		small("machines-title", "Machines").Weight(600).Grow(1),
		iconButton("new-vm", "New VM ("+keys("N")+")", lucide.Plus, func() { s.openForm("") }),
		menu("machines-menu", "All machines", []fluidui.SelectOption{
			{Value: "stop-all", Label: "Stop all VMs…", Disabled: len(in.vms) == 0},
		}, func(string) { s.start("Could not stop the VMs", s.svc.StopAll) }).Size(28, 28),
	).ID("machines-head").Align(fluidui.AlignCenter).Gap(0).Padding(0, 0, 0, space2).Fluid()

	var rows []el
	for i, vm := range in.vms {
		on := in.at.page == pageMachine && in.at.vm == vm.name || in.at.page == pageForm && in.at.vm == vm.name && vm.name != ""
		r := s.machineRow("vm-"+vm.name, vm.name, vm.detail, vm.terminals, vm.failed, on, func() { s.go_(place{page: pageMachine, vm: vm.name}) },
			func(r *fluidui.Renderer, b fluidui.Rect) { drawStatus(r, b, vm.state) })
		r.Widget.OnKey = s.arrows(in.vms, i)
		rows = append(rows, r)
	}
	switch {
	case !in.loaded && len(rows) == 0:
		for i := range 3 {
			rows = append(rows, fluidui.NewCustom(func(r *fluidui.Renderer, b fluidui.Rect) {
				r.Fill(fluidui.Rect{X: b.X + 9, Y: b.Y + 8, W: 12, H: 12}, 6, r.Theme.Border)
				r.Fill(fluidui.Rect{X: b.X + 30, Y: b.Y + 9, W: 110 - float64(i)*18, H: 10}, 3, r.Theme.Border)
				r.Fill(fluidui.Rect{X: b.X + 30, Y: b.Y + 26, W: 54, H: 8}, 3, r.Theme.Border)
			}).ID(fmt.Sprint("vm-loading-", i)).Height(px(rowHeight)).Fluid().NoShrink())
		}
	case len(rows) == 0:
		rows = append(rows, small("no-vms", "No VMs yet").Padding(space2))
	}
	local := "No terminals"
	if in.local > 0 {
		local = plural(in.local, "terminal")
	}
	rows = append(rows, s.machineRow("vm:local", "This computer", local, 0, false, in.at.page == pageMachine && in.at.vm == "", s.openLocal,
		func(r *fluidui.Renderer, b fluidui.Rect) {
			_ = r.DrawIcon(b.Inset(-2), lucide.Laptop, fluidui.IconOptions{Color: r.Theme.MutedForeground})
		}))
	machines := fluidui.ScrollArea(
		fluidui.FlexColumn(rows...).ID("machines").Gap(2).Fluid().Padding(2, 0),
	).ID("sidebar-scroll").Grow(1).Fluid().MinHeight(px(0))

	activity := ""
	if in.busy > 0 {
		activity = fmt.Sprintf("%d running", in.busy)
	} else if in.failed {
		activity = "Failed"
	}
	nav := fluidui.FlexColumn(
		s.navRow("nav-disks", "Data disks", lucide.HardDrive, count(in.disks), in.at.page == pageDisks, pageDisks),
		s.navRow("nav-activity", "Activity", lucide.Activity, activity, in.at.page == pageActivity, pageActivity),
		s.navRow("nav-settings", "Settings", lucide.Settings, "", in.at.page == pageSettings, pageSettings),
	).ID("nav").Gap(2).Fluid().NoShrink()

	inner := fluidui.FlexColumn(
		top,
		fluidui.FlexColumn(search).ID("search-box").Fluid().NoShrink().Padding(0, space1),
		head.Margin(space3, 0, 0, 0),
		machines,
		rule("nav-rule"),
		nav,
	).ID("sidebar-inner").Gap(space1).Grow(1).MinWidth(px(0)).Height(fluidui.Percent(100)).Padding(0, space2, space2, space2)
	return fluidui.FlexRow(
		inner,
		fluidui.FlexColumn().ID("sidebar-edge").Width(px(1)).Height(fluidui.Percent(100)).NoShrink().Background(fluidui.Paint{Theme: fluidui.ColorBorder}),
	).Width(px(width)).Height(fluidui.Percent(100)).NoShrink()
}

// arrows moves between the VMs with the arrow keys.
func (s *screen) arrows(vms []sidebarVM, i int) func(fluidui.Key, fluidui.Modifiers) bool {
	return func(key fluidui.Key, m fluidui.Modifiers) bool {
		to := i
		switch key {
		case fluidui.KeyDown:
			to++
		case fluidui.KeyUp:
			to--
		default:
			return false
		}
		if m != (fluidui.Modifiers{}) || to < 0 || to >= len(vms) {
			return false
		}
		s.go_(place{page: pageMachine, vm: vms[to].name})
		s.ui.FocusWidget("vm-" + vms[to].name)
		return true
	}
}

// machineRow is a machine with its status, on two lines.
func (s *screen) machineRow(id, name, detail string, terminals int, failed, on bool, fn func(), glyph func(*fluidui.Renderer, fluidui.Rect)) el {
	spoken := name + ", " + detail
	if terminals > 0 {
		spoken += ", " + plural(terminals, "terminal")
	}
	return tile(id, spoken, on, fn, func(r *fluidui.Renderer, b fluidui.Rect, t fluidui.Theme) {
		glyph(r, fluidui.Rect{X: b.X + 9, Y: b.Y + 8, W: 12, H: 12})
		right := b.X + b.W - 8
		if terminals > 0 {
			n := fmt.Sprint(terminals)
			w := textWidth(r, n, textSmall, 500)
			label(r, fluidui.Rect{X: right - w, Y: b.Y + 5, W: w + 2, H: 18}, n, textSmall, 500, t.MutedForeground)
			_ = r.DrawIcon(fluidui.Rect{X: right - w - 17, Y: b.Y + 7.5, W: 13, H: 13}, lucide.Terminal, fluidui.IconOptions{Color: t.MutedForeground})
			right -= w + 22
		}
		ink := color.Color(t.MutedForeground)
		if failed {
			ink = paletteFor(t).bad
		}
		x := b.X + 30
		label(r, fluidui.Rect{X: x, Y: b.Y + 5, W: right - x, H: 18}, name, textBody, 500, t.Foreground)
		label(r, fluidui.Rect{X: x, Y: b.Y + 23, W: b.X + b.W - 8 - x, H: 16}, detail, textSmall, 400, ink)
	}).Height(px(rowHeight)).NoShrink().Fluid()
}

func (s *screen) navRow(id, name string, glyph lucide.Icon, badge string, on bool, page string) el {
	return tile(id, name+" "+badge, on, func() { s.go_(place{page: page}) }, func(r *fluidui.Renderer, b fluidui.Rect, t fluidui.Theme) {
		_ = r.DrawIcon(fluidui.Rect{X: b.X + 7, Y: b.Y + (b.H-16)/2, W: 16, H: 16}, glyph, fluidui.IconOptions{Color: t.MutedForeground})
		w := 0.0
		if badge != "" {
			ink := t.MutedForeground
			switch p := paletteFor(t); {
			case badge == "Failed":
				ink = p.bad
			case id == "nav-activity":
				ink = p.warn
			}
			w = textWidth(r, badge, textSmall, 500)
			label(r, fluidui.Rect{X: b.X + b.W - 8 - w, Y: b.Y, W: w + 2, H: b.H}, badge, textSmall, 500, ink)
		}
		label(r, fluidui.Rect{X: b.X + 30, Y: b.Y, W: b.W - 44 - w, H: b.H}, name, textBody, 500, t.Foreground)
	}).Height(px(30)).NoShrink().Fluid()
}

// openLocal shows the terminals on this computer, and opens one if there is none.
func (s *screen) openLocal() {
	s.go_(place{page: pageMachine})
	if len(s.sessions("")) == 0 {
		s.openTerminal("")
	}
}

// besideButtons is what a header keeps free for macOS's window buttons when no
// sidebar is under them.
func besideButtons() float64 {
	if runtime.GOOS == "darwin" {
		return 76
	}
	return space2
}
