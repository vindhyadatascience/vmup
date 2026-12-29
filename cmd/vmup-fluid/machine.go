//go:build !linux || desktop

package main

import (
	"fmt"
	"image/color"

	"strconv"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"

	"github.com/vindhyadatascience/vmup/internal/desktop"
)

// header is the top of every page: what it is about, and what can be done with
// that as a whole. It moves the window.
func (s *screen) header(title el, actions ...el) el {
	return fluidui.FlexRow(append([]el{title, spacer("header-gap")}, actions...)...).Align(fluidui.AlignCenter).Gap(space2).
		Height(px(headerHeight)).Fluid().Padding(0, space6).WindowDrag()
}

func pageTitle(t, detail string) el {
	parts := []el{fluidui.Text(t).ID("title").FontSize(textTitle).Weight(600).Truncate().MinWidth(px(0))}
	if detail != "" {
		parts = append(parts, small("title-detail", detail).NoShrink())
	}
	return fluidui.FlexRow(parts...).ID("title-row").Align(fluidui.AlignCenter).Gap(space2).MinWidth(px(0))
}

type headerInputs struct {
	page    string
	vm      desktop.VM
	state   desktop.VMState
	word    string
	busy    bool
	dark    bool
	compact bool
	disks   int
	editing string
	loaded  bool
	openIn  []fluidui.SelectOption
}

func (s *screen) renderHeader() {
	in := headerInputs{page: s.at.page, dark: s.palette().dark, compact: s.compact(), loaded: s.state.Loaded}
	switch s.at.page {
	case pageMachine:
		if vm := s.vm(s.at.vm); vm != nil {
			in.state, in.word = s.status(*vm)
			in.vm, in.busy, in.openIn = *vm, s.changing(vm.Name) != nil, s.openIn()
		}
	case pageDisks:
		in.disks = len(s.state.Disks)
	case pageForm:
		in.editing = s.at.vm
	}
	s.region("header", in, func() el {
		if in.page == pageMachine || in.page == pageWelcome {
			return s.headerOf(in)
		}
		return fluidui.FlexColumn(s.headerOf(in).ID("header-row"), rule("header-rule")).Fluid()
	})
}

func (s *screen) headerOf(in headerInputs) el {
	switch in.page {
	case pageMachine:
		if in.vm.Name == "" {
			return s.header(pageTitle("This computer", ""))
		}
		return s.machineHeader(in)
	case pageForm:
		title := "New VM"
		if in.editing != "" {
			title = "Edit " + in.editing
		}
		return s.header(pageTitle(title, ""), button("form-cancel", "Cancel", 0, fluidui.Ghost, s.closeForm),
			button("form-review", "Review…", 0, fluidui.Default, s.reviewForm))
	case pageDisks:
		if in.disks == 0 {
			return s.header(pageTitle("Data disks", ""))
		}
		return s.header(pageTitle("Data disks", fmt.Sprint(in.disks)),
			button("disk-import", "Import…", lucide.Import, fluidui.Outline, func() { s.newDisk(true) }),
			button("disk-new", "New disk…", lucide.Plus, fluidui.Default, func() { s.newDisk(false) }))
	case pageActivity:
		return s.header(pageTitle("Activity", ""))
	case pageSettings:
		return s.header(pageTitle("Settings", ""))
	}
	return s.header(fluidui.FlexRow().ID("title-row"))
}

func (s *screen) palette() palette {
	if s.theming != nil && s.theming.view.Theme.Dark {
		return darkPalette
	}
	return lightPalette
}

func (s *screen) machineHeader(in headerInputs) el {
	vm, p := in.vm, s.palette()
	ink := p.dim
	switch in.state {
	case desktop.VMRunning:
		ink = p.ok
	case desktop.VMChanging:
		ink = p.warn
	case desktop.VMUnknown:
		ink = p.bad
	}
	title := fluidui.FlexRow(
		statusGlyph("title-status", in.state),
		fluidui.Text(vm.Name).ID("title").FontSize(textTitle).Weight(600).Truncate().MinWidth(px(0)),
		fluidui.Text(in.word).ID("title-word").FontSize(textSmall).Weight(500).Color(ink).NoShrink(),
	).ID("title-row").Align(fluidui.AlignCenter).Gap(space2).MinWidth(px(0))

	run := vm.State == desktop.VMRunning
	var actions []el
	switch vm.State {
	case desktop.VMRunning:
		actions = append(actions,
			button("vm-stop", "Stop…", lucide.Square, fluidui.Outline, func() {
				s.start("Could not stop "+vm.Name, func() (int, error) { return s.svc.StopVM(vm.Name) })
			}).Disabled(in.busy))
	default:
		actions = append(actions,
			button("vm-start", "Start", lucide.Play, fluidui.Default, func() {
				s.start("Could not start "+vm.Name, func() (int, error) { return s.svc.StartVM(vm.Name) })
			}).Disabled(in.busy || vm.State == desktop.VMChanging))
	}
	options := []fluidui.SelectOption{
		{Value: "edit", Label: "Edit…", Icons: fluidui.IconSlots{Leading: lucide.Pencil}, Disabled: in.busy},
		{Value: "attach", Label: "Attach disk…", Icons: fluidui.IconSlots{Leading: lucide.HardDrive}, Disabled: in.busy || !run},
		{Kind: fluidui.MenuSeparator, Value: "sep-1"},
		{Value: "open-in", Label: "Open in another terminal", Icons: fluidui.IconSlots{Leading: lucide.SquareTerminal}, Disabled: !run, Children: in.openIn},
		{Value: "tunnel-shell", Label: "Open shell through a tunnel", Disabled: !run, Inset: true},
		{Kind: fluidui.MenuSeparator, Value: "sep-2"},
		{Value: "destroy", Label: "Destroy…", Icons: fluidui.IconSlots{Leading: lucide.Trash}, Variant: fluidui.Destructive, Disabled: in.busy},
	}
	actions = append(actions, menu("vm-menu", "More for "+vm.Name, options, func(v string) { s.machineAction(vm.Name, v) }))
	return s.header(title, actions...)
}

// openIn lists the terminals outside the app.
func (s *screen) openIn() []fluidui.SelectOption {
	set := s.state.Settings
	automatic := "Preferred terminal"
	if set.Terminal == "" && set.AutomaticTerminal != "" {
		automatic += " (" + set.AutomaticTerminal + ")"
	}
	out := []fluidui.SelectOption{{Value: "open-in:", Label: automatic}}
	for _, t := range set.Terminals {
		out = append(out, fluidui.SelectOption{Value: "open-in:" + t.ID, Label: t.Name})
	}
	return out
}

func (s *screen) machineAction(vm, action string) {
	if id, ok := strings.CutPrefix(action, "open-in:"); ok {
		s.do("Could not open the terminal", func() error { return s.svc.OpenSSH(vm, id) })
		return
	}
	switch action {
	case "edit":
		s.openForm(vm)
	case "attach":
		s.attachDisk(vm, "")
	case "tunnel-shell":
		s.start("Could not open the shell", func() (int, error) { return s.svc.OpenTunnelShell(vm, "") })
	case "destroy":
		s.start("Could not destroy "+vm, func() (int, error) { return s.svc.DestroyVM(vm) })
	}
}

type stripInputs struct {
	at       place
	sessions []desktop.Terminal
	run      bool
	split    bool
	zen      bool
	compact  bool
	failed   bool
}

// renderStrip draws the tabs of a machine: its facets, then its terminals.
func (s *screen) renderStrip() {
	if s.at.page != pageMachine {
		return
	}
	in := stripInputs{at: s.at, sessions: s.sessions(s.at.vm), run: s.at.vm == "", split: s.split, zen: s.zen, compact: s.compact()}
	if vm := s.vm(s.at.vm); vm != nil {
		in.run = vm.State == desktop.VMRunning
	}
	s.region("strip", in, func() el { return s.strip(in) })
}

func (s *screen) strip(in stripInputs) el {
	var tabs []el
	add := func(id, name string, glyph lucide.Icon, tab string) {
		tabs = append(tabs, s.tab(id, name, glyph, in.at.tab == tab, false, func() { s.go_(place{pageMachine, in.at.vm, tab}) }))
	}
	if in.zen {
		tabs = append(tabs, fluidui.FlexRow().ID("tab-zen-space").Width(px(besideButtons())).NoShrink())
	} else if in.at.vm != "" {
		add("tab-overview", "Overview", 0, tabOverview)
		add("tab-files", "Files", 0, tabFiles)
		add("tab-activity", "Activity", 0, tabActivity)
		if in.run || len(in.sessions) > 0 {
			tabs = append(tabs, fluidui.FlexRow().ID("tab-rule").Width(px(1)).Height(px(16)).Margin(0, space2).NoShrink().
				Background(fluidui.Paint{Theme: fluidui.ColorBorder}))
		}
	}
	for i, t := range in.sessions {
		id := strconv.Itoa(t.ID)
		name := "Terminal"
		if in.at.vm == "" {
			name = "Shell"
		}
		if i > 0 {
			name += fmt.Sprintf(" %d", i+1)
		}
		if !t.Running {
			name += " (ended)"
		}
		on := in.at.tab == id
		tabs = append(tabs, fluidui.FlexRow(
			s.tab("tab-"+id, name, lucide.Terminal, on, true, func() { s.go_(place{pageMachine, in.at.vm, id}) }),
			iconButton("close-"+id, "Close "+name, lucide.X, func() { s.svc.CloseTerminal(t.ID) }).Size(20, 20).Margin(0, 6, 0, -28),
		).ID("tab-"+id+"-box").Align(fluidui.AlignCenter).NoShrink())
	}
	if in.run {
		if len(in.sessions) == 0 {
			tabs = append(tabs, s.tab("open-terminal", "Open terminal", lucide.Plus, false, false, func() { s.openTerminal(in.at.vm) }))
		} else {
			tabs = append(tabs, iconButton("open-terminal", "New terminal ("+keys("T")+")", lucide.Plus, func() { s.openTerminal(in.at.vm) }))
		}
	}
	left := fluidui.FlexRow(tabs...).ID("tabs").Align(fluidui.AlignCenter).Gap(2).Height(px(stripHeight)).Grow(1).MinWidth(px(0)).ClipContent()
	parts := []el{left}
	if in.at.term() != 0 {
		if len(in.sessions) > 1 && !in.compact {
			name := "Show two terminals side by side"
			if in.split {
				name = "Show one terminal"
			}
			parts = append(parts, iconButton("split", name, lucide.Columns2, func() { s.split = !s.split; s.render(); s.focusTerminal(s.at.term()) }))
		}
		if in.zen {
			parts = append(parts, iconButton("zen", "Back to the window ("+shiftKeys("F")+")", lucide.Minimize2, s.toggleZen))
		} else {
			parts = append(parts, iconButton("zen", "Only the terminal ("+shiftKeys("F")+")", lucide.Maximize2, s.toggleZen))
		}
	}
	bar := fluidui.FlexRow(parts...).ID("strip-bar").Align(fluidui.AlignCenter).Gap(2).Padding(0, space4, 0, space6-10).Fluid().Height(px(stripHeight))
	if in.zen {
		bar = bar.WindowDrag()
	}
	return fluidui.FlexColumn(bar, rule("strip-rule")).Fluid()
}

// tab is a tab's name with a line under it if it is the one shown. One with a
// close button leaves room for that.
func (s *screen) tab(id, name string, glyph lucide.Icon, on, closes bool, fn func()) el {
	e := fluidui.Button(name).ID(id).Variant(fluidui.Ghost).OnClick(fn).Height(px(stripHeight)).NoShrink()
	pad := fluidui.Edges{Left: 10, Right: 10}
	if closes {
		pad.Right = 30
	}
	width := s.nameWidth(name) + pad.Left + pad.Right
	if glyph != 0 {
		width += 20
	}
	e = e.Width(px(width))
	e.Widget.PaintControl = func(r *fluidui.Renderer, w *fluidui.Widget, st fluidui.ControlState) bool {
		s.measure(r, name)
		b, t := w.Bounds, r.Theme
		ink, weight := t.MutedForeground, 500
		if on || st.Hovered {
			ink = t.Foreground
		}
		if on {
			r.Fill(fluidui.Rect{X: b.X + pad.Left, Y: b.Y + b.H - 2, W: b.W - 2*pad.Left, H: 2}, 1, t.Ring)
		}
		if st.Focused {
			focusRing(r, b.Inset(3), radiusRow)
		}
		in := fluidui.Rect{X: b.X + pad.Left, Y: b.Y, W: b.W - pad.Left - pad.Right + 2, H: b.H}
		if glyph != 0 {
			_ = r.DrawIcon(fluidui.Rect{X: in.X, Y: b.Y + (b.H-14)/2, W: 14, H: 14}, glyph, fluidui.IconOptions{Color: ink})
			in.X, in.W = in.X+20, in.W-20
		}
		label(r, in, name, textBody, weight, ink)
		return true
	}
	return e
}

func (s *screen) toggleZen() {
	if s.at.term() == 0 {
		return
	}
	s.zen = !s.zen
	s.render()
	s.focusTerminal(s.at.term())
}

type bannerInputs struct {
	op     desktop.Op
	detail string
	dark   bool
	narrow bool
	ended  int // the terminal shown, if its program has ended
}

// renderBanner says what is being done to the VM, or that it did not work.
func (s *screen) renderBanner() {
	in := bannerInputs{dark: s.palette().dark, narrow: s.compact()}
	if s.at.vm != "" && s.at.tab != tabActivity {
		if o := s.running(func(o desktop.Op) bool { return o.VM == s.at.vm && !s.asking(o) && !(o.Copies && s.at.tab == tabFiles) }); o != nil {
			in.op, in.detail = *o, s.lastLine(o.ID)
		} else if o := s.failure(s.at.vm); o != nil {
			in.op, in.detail = *o, sentence(o.Message)
		}
	}
	if id := s.at.term(); id != 0 && in.op.ID == 0 {
		for _, t := range s.sessions(s.at.vm) {
			if t.ID == id && !t.Running {
				in.ended = id
			}
		}
	}
	s.region("banner", in, func() el {
		if in.ended != 0 {
			vm := s.at.vm
			return fluidui.FlexRow(
				text("ended-text", "This terminal has ended.").Grow(1),
				button("ended-again", "Open it again", lucide.RotateCcw, fluidui.Outline, func() { s.reopenTerminal(vm, in.ended) }),
			).Align(fluidui.AlignCenter).Gap(space2).Padding(6, space6).Fluid().Background(fluidui.Paint{Theme: fluidui.ColorMuted})
		}
		if in.op.ID == 0 {
			return fluidui.FlexRow()
		}
		return s.banner(in)
	})
}

func (s *screen) banner(in bannerInputs) el {
	o, p := in.op, s.palette()
	log := button("banner-log", "Show log", 0, fluidui.Ghost, func() { s.op[o.VM] = o.ID; s.go_(place{pageMachine, o.VM, tabActivity}) })
	if o.Status == desktop.OpRunning {
		detail := in.detail
		title := o.Title + "…"
		if o.Cancelling {
			title = "Cancelling…"
		}
		bar := fluidui.NewProgress(0).ID("banner-progress").Fluid().Height(px(2))
		if o.Progress != nil {
			bar.Widget.Value = float64(o.Progress.Percent) / 100
			detail = fmt.Sprintf("%d%% of %s · %s", o.Progress.Percent, o.Progress.File, o.Progress.Detail)
		} else {
			bar.Widget.Indeterminate = true
		}
		return fluidui.FlexColumn(
			fluidui.FlexRow(
				fluidui.NewSpinner().ID("banner-spinner").Size(16, 16).NoShrink(),
				text("banner-title", title).Weight(600).NoShrink(),
				small("banner-detail", detail).Truncate().Grow(1).Basis(px(0)).MinWidth(px(0)),
				log,
				button("banner-cancel", "Cancel", 0, fluidui.Ghost, func() { s.svc.Cancel(o.ID) }).Disabled(o.Cancelling),
			).ID("banner-row").Align(fluidui.AlignCenter).Gap(space2).Padding(6, space6).Fluid(),
			bar,
		).Fluid().Background(fluidui.Solid(p.infoWash))
	}
	wash, ink, glyph := p.badWash, p.bad, lucide.CircleX
	if o.Status == desktop.OpPartial {
		wash, ink, glyph = p.warnWash, p.warn, lucide.TriangleAlert
	}
	actions := []el{log}
	if o.NeedsLogin != "" {
		actions = append(actions, button("banner-login", "Log in", lucide.LogIn, fluidui.Outline, func() {
			s.start("Could not log in", func() (int, error) { return s.svc.Login(o.NeedsLogin) })
		}))
	} else if o.CanRetry {
		actions = append(actions, button("banner-retry", "Try again", lucide.RotateCcw, fluidui.Outline, func() {
			s.dismissed[o.ID] = true
			s.start("Could not try again", func() (int, error) { return s.svc.Retry(o.ID) })
		}))
	}
	actions = append(actions, iconButton("banner-dismiss", "Dismiss", lucide.X, func() { s.dismissed[o.ID] = true; s.render() }))
	title := o.Title + " failed"
	if o.Status == desktop.OpPartial {
		title = o.Title + ": not all of it worked"
	}
	return fluidui.FlexColumn(
		fluidui.FlexRow(append([]el{
			icon("banner-icon", glyph, 16, ink),
			fluidui.FlexColumn(
				text("banner-title", title).Weight(600).Truncate(),
				fluidui.Text(in.detail).ID("banner-detail").FontSize(textSmall).Truncate(),
			).ID("banner-text").Grow(1).Basis(px(0)).MinWidth(px(0)),
		}, actions...)...).ID("banner-row").Align(fluidui.AlignCenter).Gap(space2).Padding(6, space6).Fluid(),
	).Fluid().Background(fluidui.Solid(wash))
}

type overviewInputs struct {
	vm      desktop.VM
	info    desktop.VMInfo
	local   bool
	busy    bool
	reveal  bool
	columns int
	dark    bool
}

func (s *screen) renderOverview() {
	in := overviewInputs{local: s.at.vm == "", reveal: s.reveal, dark: s.palette().dark, columns: 1}
	switch {
	case s.width >= wideFrom:
		in.columns = 3
	case s.width >= 980:
		in.columns = 2
	}
	if vm := s.vm(s.at.vm); vm != nil {
		in.vm, in.info, in.busy = *vm, s.infos[vm.Name], s.changing(vm.Name) != nil
	}
	s.region("page", in, func() el {
		if in.local {
			return empty("local", lucide.SquareTerminal, "No terminal is open", "Open a shell on this computer. It closes with vmup.",
				button("local-open", "Open a terminal", lucide.Plus, fluidui.Default, func() { s.openTerminal("") }))
		}
		return s.overview(in)
	})
}

// services are what usually listens on a port, to help the user find the right
// one. It is a guess and worded as one.
var services = map[string]string{
	"22": "SSH, for copying files", "80": "usually a web page", "443": "usually a web page", "3838": "usually Shiny",
	"5432": "usually PostgreSQL", "6006": "usually TensorBoard", "8080": "usually a web page", "8787": "usually RStudio", "8888": "usually Jupyter",
}

func (s *screen) overview(in overviewInputs) el {
	left := []el{s.connections(in), s.signIn(in)}
	right := []el{s.disksOf(in), s.facts(in)}
	var alert []el
	if in.vm.StatusError != "" {
		alert = append(alert, s.note("vm-problem", lucide.TriangleAlert, s.palette().bad, s.palette().badWash, "The VM could not be read: "+in.vm.StatusError))
	}
	if in.columns == 1 {
		return scrollRegion("page", pageWidth, append(alert, append(left, right...)...)...)
	}
	column := func(id string, children []el) el {
		return fluidui.FlexColumn(children...).ID(id).Gap(space5).Basis(px(0)).Grow(1).MinWidth(px(0))
	}
	width, columns := pageWidth, []el{column("overview-left", left), column("overview-right", right)}
	if in.columns == 3 {
		width = widePage
		columns = []el{column("overview-left", left[:1]), column("overview-middle", []el{left[1], right[0]}), column("overview-right", right[1:])}
	}
	return scrollRegion("page", width, append(alert,
		fluidui.FlexRow(columns...).ID("overview-columns").Gap(space5).Align(fluidui.AlignStart).Fluid())...)
}

// note is a line on a wash of its colour, above what it is about.
func (s *screen) note(id string, glyph lucide.Icon, ink, wash color.Color, t string, actions ...el) el {
	return fluidui.FlexRow(append([]el{
		icon(id+"-icon", glyph, 16, ink),
		text(id+"-text", t).Grow(1).Basis(px(0)).MinWidth(px(0)),
	}, actions...)...).ID(id).Align(fluidui.AlignCenter).Gap(space3).Padding(space2, space3+2).Fluid().Background(fluidui.Solid(wash)).Radius(radiusCard)
}

func (s *screen) connections(in overviewInputs) el {
	vm := in.vm
	run := vm.State == desktop.VMRunning
	var rows []el
	up, down, primary := 0, 0, false
	for _, p := range vm.Ports {
		if p.Up {
			up++
		} else {
			down++
		}
		id := "port-" + p.Local + "-" + p.Remote
		detail := sentence(services[p.Remote])
		if p.Remote != p.Local || detail == "" {
			detail = "Port " + p.Remote + " on the VM"
			if name := services[p.Remote]; name != "" {
				detail += ", " + name
			}
		}
		glyph, ink := lucide.Unplug, color.Color(fluidui.ColorMutedForeground)
		if p.Up {
			glyph, ink = lucide.Plug, s.palette().ok
		}
		parts := []el{
			icon(id+"-icon", glyph, 16, ink),
			fluidui.FlexColumn(
				text(id+"-name", "localhost:"+p.Local).Weight(500).Truncate(),
				small(id+"-detail", detail).Truncate(),
			).ID(id + "-text").Grow(1).Basis(px(0)).MinWidth(px(0)),
		}
		switch {
		case p.URL != "":
			v := fluidui.Outline
			if !primary {
				v, primary = fluidui.Default, true
			}
			parts = append(parts, button(id+"-open", "Open in browser", 0, v, func() {
				s.do("Could not open the browser", func() error { return s.svc.OpenTunnel(vm.Name, p.Local) })
			}).AccessibleName("Open localhost:"+p.Local+" in the browser"))
		case p.Up:
			parts = append(parts, small(id+"-state", "Open"))
		default:
			parts = append(parts, small(id+"-state", "Closed"))
		}
		rows = append(rows, row(id, parts...))
	}
	if len(rows) == 0 {
		rows = append(rows, row("no-ports", text("no-ports-text", "No ports are set up. Edit the VM to add some.").Muted()))
	}
	var trailing []el
	if run && down > 0 {
		open := func() {
			s.start("Could not open the tunnels", func() (int, error) { return s.svc.StartTunnels(vm.Name) })
		}
		if up > 0 {
			trailing = append(trailing, s.link("tunnels-open", "Open the rest", open).Disabled(in.busy))
		} else {
			trailing = append(trailing, button("tunnels-open", "Open tunnels", lucide.Plug, fluidui.Default, open).Height(px(28)).Margin(0, -(space3+2), 0, 0).Disabled(in.busy))
		}
	}
	if up > 0 {
		trailing = append(trailing, s.link("tunnels-close", "Close all", func() {
			s.start("Could not close the tunnels", func() (int, error) { return s.svc.StopTunnels(vm.Name) })
		}).Disabled(in.busy))
	}
	card := section("connections", "Tunnels", fluidui.FlexRow(trailing...).ID("tunnels-actions").Gap(space4), rows...)
	return card
}

func (s *screen) signIn(in overviewInputs) el {
	password := "••••••••••••"
	glyph, name := lucide.Eye, "Show the password"
	if in.reveal {
		password, glyph, name = in.info.Password, lucide.EyeOff, "Hide the password"
	}
	return section("signin", "Signing in", el{},
		fact("user", "Username", mono("user-value", in.vm.Username).Truncate(), s.copyButton("user-copy", "Copy the username", in.vm.Username)),
		fact("password", "Password", mono("password-value", password).Truncate(),
			iconButton("password-show", name, glyph, func() { s.reveal = !s.reveal; s.render() }),
			s.copyButton("password-copy", "Copy the password", in.info.Password)),
		fact("ssh", "SSH", mono("ssh-value", in.info.SSHCommand).Truncate(), s.copyButton("ssh-copy", "Copy the SSH command", in.info.SSHCommand)),
	)
}

func (s *screen) copyButton(id, name, value string) el {
	return iconButton(id, name, lucide.Copy, func() {
		s.copy(value)
		s.toast("Copied", "", fluidui.Default)
	})
}

func (s *screen) facts(in overviewInputs) el {
	vm := in.vm
	image := vm.Image
	if in.info.Config.ImageProject != "" {
		image += " (" + in.info.Config.ImageProject + ")"
	}
	edit := s.link("vm-edit", "Edit…", func() { s.openForm(vm.Name) }).Disabled(in.busy)
	return section("facts", "Machine", edit,
		fact("fact-type", "Type", text("fact-type-value", vm.MachineType).Truncate()),
		fact("fact-boot", "Boot disk", text("fact-boot-value", vm.BootDiskGB+" GB").Truncate()),
		fact("fact-image", "Image", text("fact-image-value", image).Truncate()),
		fact("fact-zone", "Zone", text("fact-zone-value", vm.Zone).Truncate()),
		fact("fact-project", "Project", text("fact-project-value", vm.Project).Truncate()),
	)
}

func (s *screen) disksOf(in overviewInputs) el {
	vm := in.vm
	var rows []el
	for _, d := range vm.Disks {
		id := "vmdisk-" + d.Name
		detail := d.SizeGB + " GB, read and write"
		if d.ReadOnly {
			detail = d.SizeGB + " GB, read only"
		}
		rows = append(rows, row(id,
			icon(id+"-icon", lucide.HardDrive, 16, fluidui.ColorMutedForeground),
			fluidui.FlexColumn(
				text(id+"-name", d.Name).Weight(500).Truncate(),
				small(id+"-detail", detail).Truncate(),
			).ID(id+"-text").Grow(1).Basis(px(0)).MinWidth(px(0)),
			s.link(id+"-detach", "Detach…", func() { s.detachDisk(d.Name, []string{vm.Name}) }).Disabled(in.busy),
		))
	}
	if len(rows) == 0 {
		rows = append(rows, row("no-disks", text("no-disks-text", "No data disk is attached.").Muted()))
	}
	attach := s.link("vm-attach", "Attach…", func() { s.attachDisk(vm.Name, "") }).
		Disabled(in.busy || vm.State != desktop.VMRunning)
	return section("vmdisks", "Data disks", attach, rows...)
}

func (s *screen) renderWelcome() {
	loaded := s.state.Loaded
	s.region("page", [2]any{"welcome", loaded}, func() el {
		if !loaded {
			return fluidui.FlexColumn(
				fluidui.NewSpinner().ID("welcome-spinner").Size(24, 24),
				text("welcome-loading", "Reading your VMs…").Muted(),
			).Gap(space3).Center().Fill()
		}
		return empty("welcome", lucide.Server, "Create your first VM",
			"It runs in your own Google Cloud project. vmup tunnels its ports to this computer, so RStudio or Jupyter on it opens in your browser.",
			button("welcome-new", "New VM…", lucide.Plus, fluidui.Default, func() { s.openForm("") }))
	})
}
