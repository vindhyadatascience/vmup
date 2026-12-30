//go:build !linux || desktop

package main

import (
	"cmp"
	"log"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/window"

	"github.com/vindhyadatascience/vmup/internal/core"
	"github.com/vindhyadatascience/vmup/internal/desktop"
	"github.com/vindhyadatascience/vmup/internal/pty"
)

// The pages the window can show beside its sidebar.
const (
	pageMachine  = "machine"  // a VM, or this computer if place.vm is empty
	pageForm     = "form"     // a new VM, or the one in place.vm to edit
	pageDisks    = "disks"    // the data disks
	pageActivity = "activity" // what vmup is doing and did
	pageSettings = "settings"
	pageWelcome  = "welcome" // no VM is chosen, or there are none
)

// The tabs of a machine. Its terminals are tabs too, called by their ID.
const (
	tabOverview = "overview"
	tabFiles    = "files"
	tabActivity = "activity"
)

// place is what the window shows.
type place struct{ page, vm, tab string }

// term is the ID of the terminal shown, or 0.
func (p place) term() int {
	id, err := strconv.Atoi(p.tab)
	if p.page != pageMachine || err != nil {
		return 0
	}
	return id
}

// screen is the window's content and what it knows of the app's state. All of it
// belongs to the UI goroutine, apart from what mu guards.
type screen struct {
	svc          *desktop.App
	pickPath     func(folder bool, from string) (string, error) // the system's file chooser, which begins at from
	setClipboard func(text string) bool

	state     desktop.State
	logs      map[int][]desktop.Line // by operation
	infos     map[string]desktop.VMInfo
	unread    map[string]string // why there is no info on a VM
	opsEnded  int               // when infos were read
	dismissed map[int]bool      // operations whose failure the user has seen

	at      place
	tabs    map[string]string // the tab last shown of each machine
	op      map[string]int    // the operation shown, on the Activity page ("") and tab
	log     logView           // how its log is scrolled
	reveal  bool              // the password is shown
	split   bool              // two terminals side by side
	zen     bool              // the terminal has the window to itself
	nosetup bool              // setup is done, or the user would rather see the VMs
	checked bool              // the user has checked again whether gcloud is there
	scroll  bool              // the sidebar is to show the VM
	form    *vmForm
	files   map[string]*filesForm
	setting *settingsForm
	find    *fluidui.Property[string] // which data disks are listed
	finding *finder                   // in a terminal

	theming   *theming
	toasts    *fluidui.Toaster
	failures  []string // the IDs of those that stay, oldest first
	regions   map[string]any
	rebuilt   bool   // a region was, since the last layout
	pressed   bool   // the pointer is down on a control of a region
	dialog    string // the ID of the open dialog
	dialogs   int
	width     float64 // of the window, as last laid out
	height    float64
	last      map[string]int // the terminal last shown of each machine
	stood     int            // where the VM shown was in the sidebar
	offscreen bool           // the window has no frame, for pictures
	terms     map[int]*termView
	backlog   []pty.Output       // not yet written to terms, oldest first
	widths    map[string]float64 // of the names of tabs, once painted

	mu   sync.Mutex // guards view for other goroutines
	view *window.View
	ui   *fluidui.UI
}

func newScreen() *screen {
	return &screen{
		logs: map[int][]desktop.Line{}, infos: map[string]desktop.VMInfo{}, unread: map[string]string{}, dismissed: map[int]bool{},
		at: place{page: pageWelcome}, tabs: map[string]string{}, op: map[string]int{}, files: map[string]*filesForm{},
		regions: map[string]any{}, terms: map[int]*termView{}, width: 1040, height: 700, last: map[string]int{}, widths: map[string]float64{},
		find: fluidui.NewProperty(""),
	}
}

// content is the frame of the window. render fills its regions; only the
// terminals live outside of them, because they have to outlast a change of page.
func (s *screen) content() el {
	column := func(id string, children ...el) el {
		return fluidui.FlexColumn(children...).ID(id).MinWidth(px(0)).MinHeight(px(0))
	}
	return fluidui.FlexColumn(
		fluidui.FlexRow(
			column("sidebar").NoShrink().Height(fluidui.Percent(100)).Background(fluidui.Paint{Theme: fluidui.ColorSidebar}),
			column("main",
				column("notice").NoShrink().Fluid(),
				column("header").NoShrink().Fluid(),
				column("strip").NoShrink().Fluid(),
				column("banner").NoShrink().Fluid(),
				column("page").Grow(1).Fluid(),
				column("terms",
					fluidui.FlexRow().ID("terms-row").Grow(1).Basis(px(0)).Fluid().MinHeight(px(0)).Align(fluidui.AlignStretch).Gap(1).
						Background(fluidui.Paint{Theme: fluidui.ColorBorder}),
					fluidui.FlexRow().ID("find").Absolute(px(space2), px(space6), fluidui.Length{}, fluidui.Length{}),
				).Grow(1).Fluid(),
			).Grow(1).Height(fluidui.Percent(100)),
		).ID("window").Fill(),
		fluidui.FlexColumn().ID("overlays"),
		fluidui.NewToaster(fluidui.ToasterOptions{}).ID("toasts").Into(&s.toasts),
	).ID("root").Fill()
}

// attach is called with the window's view before its first frame.
func (s *screen) attach(v *window.View, theme string) {
	s.mu.Lock()
	s.view, s.ui = v, v.UI
	s.mu.Unlock()
	s.theming = newTheming(v, cmp.Or(theme, s.svc.State().Settings.Theme, core.ThemeSystem))
	v.UI.OnKey = s.shortcut
	v.OnThemeFrame = func(fluidui.Theme) { s.post(s.render) }
	s.post(func() { s.takeLines(s.svc.Lines()) }) // what came before there was a view
	s.setState(s.svc.State())
}

// post runs fn on the UI goroutine, once there is one, and paints the window
// after it: a widget changed from outside the toolkit's own events, such as a
// terminal written to, is not painted until something else asks for it.
func (s *screen) post(fn func()) {
	s.mu.Lock()
	v := s.view
	s.mu.Unlock()
	if v != nil {
		v.UI.Post(func() {
			fn()
			v.Invalidate()
		})
	}
}

// do runs what may take a while off the UI goroutine and shows its error.
func (s *screen) do(failed string, fn func() error) {
	go func() {
		if err := fn(); err != nil {
			s.post(func() { s.toast(failed, sentence(err.Error()), fluidui.Destructive) })
		}
	}()
}

// start is do for the operations of the app, whose IDs nobody needs here.
func (s *screen) start(failed string, fn func() (int, error)) {
	s.do(failed, func() error { _, err := fn(); return err })
}

// toast shows a message for a while. One of a failure stays until dismissed.
func (s *screen) toast(title, description string, v fluidui.Variant) {
	s.addToast(fluidui.ToastOptions{Title: title, Description: description, Variant: v})
}

// mostFailures is how many toasts of failures there are at once. The toolkit
// shows three toasts, and others wait until one of them is gone, so these must
// leave room. Activity has what goes.
const mostFailures = 2

// addToast shows a toast in place of one that says the same.
func (s *screen) addToast(o fluidui.ToastOptions) {
	o.Persistent = o.Variant == fluidui.Destructive
	for _, was := range s.toasts.State() {
		if was.Title == o.Title && was.Description == o.Description || o.ID != "" && was.ID == o.ID {
			_ = s.toasts.Dismiss(was.ID)
		}
	}
	id, err := s.toasts.Add(o)
	if err != nil {
		log.Print(o.Title, ": ", o.Description)
		return
	}
	// The toolkit's toasts tell a screen reader nothing but their buttons.
	s.say(o.Persistent, o.Title, o.Description)
	if w, ok := s.ui.Lookup(id); ok {
		name := strings.TrimSpace(o.Title + ". " + o.Description)
		w.Accessibility = &fluidui.AccessibilityOptions{Label: &name}
		if o.Persistent {
			w.Accessibility.Role = fluidui.AccessibilityAlert
		}
	}
	if o.Persistent {
		var kept []string
		for _, id := range s.failures {
			if slices.ContainsFunc(s.toasts.State(), func(t fluidui.ToastState) bool { return t.ID == id }) {
				kept = append(kept, id)
			}
		}
		s.failures = append(kept, id)
		for len(s.failures) > mostFailures {
			_ = s.toasts.Dismiss(s.failures[0])
			s.failures = s.failures[1:]
		}
	}
}

// opToast is the ID of the toast that says how an operation ended.
func opToast(id int) string { return "toast-op-" + strconv.Itoa(id) }

// told is whether the page shown says itself how an operation on it ended. The
// banner does, unless the terminal has the window to itself or the VM is gone, but for a copy that
// worked only its row on Files does.
func (s *screen) told(o desktop.Op) bool {
	switch {
	case s.at.page == pageActivity:
		return true
	case o.VM == "" || s.at.page != pageMachine || s.at.vm != o.VM || s.vm(o.VM) == nil || s.zen:
		return false
	case o.Copies && o.Status == desktop.OpDone:
		return s.at.tab == tabFiles || s.at.tab == tabActivity
	}
	return true
}

// clearToasts takes away the toasts of failures that the page shown tells of, and
// those of what is being tried again.
func (s *screen) clearToasts() {
	if s.toasts == nil {
		return
	}
	for _, t := range s.toasts.State() {
		i := slices.IndexFunc(s.state.Ops, func(o desktop.Op) bool { return opToast(o.ID) == t.ID })
		if i < 0 {
			continue
		}
		o := s.state.Ops[i]
		again := slices.ContainsFunc(s.state.Ops[:i], func(newer desktop.Op) bool { return newer.Title == o.Title })
		if again || s.told(o) {
			_ = s.toasts.Dismiss(t.ID)
		}
	}
}

// setState takes a new state from the app, on any goroutine.
func (s *screen) setState(st desktop.State) {
	s.post(func() {
		old := s.state
		if st.Seq < old.Seq {
			return
		}
		s.state = st
		if st.Preflight != nil && st.Preflight.Ready {
			s.nosetup = true // a login that runs out later has only the banner
		}
		s.dropLogs()
		s.announce(old)
		s.syncTerminals()
		s.settle()
		s.loadInfo()
		s.render()
	})
}

// addLines takes new lines of the operations' logs, on any goroutine.
func (s *screen) addLines(lines []desktop.Line) {
	s.post(func() {
		s.takeLines(lines)
		s.render()
	})
}

func (s *screen) takeLines(lines []desktop.Line) {
	for _, l := range lines {
		of := s.logs[l.Op]
		for len(of) <= l.Index {
			of = append(of, desktop.Line{})
		}
		of[l.Index] = l
		s.logs[l.Op] = of
	}
}

// dropLogs forgets the logs of operations that the app has forgotten. Lines come
// before the state that has their operation, so newer ones are kept.
func (s *screen) dropLogs() {
	if len(s.state.Ops) == 0 {
		return
	}
	newest := s.state.Ops[0].ID
	for id := range s.logs {
		if id < newest && !slices.ContainsFunc(s.state.Ops, func(o desktop.Op) bool { return o.ID == id }) {
			delete(s.logs, id)
		}
	}
}

// The toolkit's terminal needs seconds for the output that can be waiting, as it
// is when the window was closed for a while, since nothing posted runs meanwhile.
// So it is written in pieces, for no longer than this in a frame.
const (
	outputTime  = 30 * time.Millisecond
	outputPiece = 4 << 10
)

// output takes a terminal's output from the PTY manager, on its goroutine.
func (s *screen) output(out pty.Output) {
	s.post(func() { s.queueOutput(out) })
}

func (s *screen) queueOutput(out pty.Output) {
	if s.backlog = append(s.backlog, out); len(s.backlog) == 1 {
		s.writeOutput() // otherwise that is due already
	}
}

// writeOutput has the terminals take from the backlog, and the next frame go on
// with what is left.
func (s *screen) writeOutput() {
	for began := time.Now(); len(s.backlog) > 0; {
		if time.Since(began) > outputTime {
			s.post(s.writeOutput)
			return
		}
		out := s.backlog[0]
		if n := outputPiece; len(out.Data) > n {
			rest := pty.Output{ID: out.ID, Offset: out.Offset + int64(n), Data: out.Data[n:]}
			out.Data, s.backlog[0] = out.Data[:n], rest
		} else {
			s.backlog = s.backlog[1:]
		}
		if t := s.terms[out.ID]; t != nil {
			if instead := t.output(out); len(instead.Data) > 0 {
				s.backlog = slices.Insert(s.backlog, 0, instead)
			}
		}
	}
	s.backlog = nil
}

// announce says how an operation ended, if the page shown does not.
func (s *screen) announce(old desktop.State) {
	s.clearToasts()
	for _, o := range justEnded(old, s.state) {
		if o.Login != "" && (s.noticed() || s.needsSetup()) {
			continue // the banner, or the list of steps, says it
		}
		switch {
		case s.told(o):
			s.sayEnded(o)
		case o.Status == desktop.OpDone && o.Login != "":
			s.toast(finished(o.Title), "", fluidui.Default)
		case o.Status == desktop.OpDone:
			s.toast(finished(o.Title), "It took "+took(o)+".", fluidui.Default)
		default:
			s.addToast(fluidui.ToastOptions{ID: opToast(o.ID), Title: unfinished(o), Description: sentence(o.Message), Variant: fluidui.Destructive,
				ActionLabel: "Show log", OnAction: func() { s.showLog(o) }})
		}
	}
}

// done is the first word of an operation's title once it is finished.
var done = map[string]string{
	"Start": "Started", "Stop": "Stopped", "Create": "Created", "Update": "Updated", "Destroy": "Destroyed", "Attach": "Attached",
	"Detach": "Detached", "Open": "Opened", "Close": "Closed", "Copy": "Copied", "Import": "Imported", "Grow": "Grew",
	"Delete": "Deleted", "Log": "Logged", "Switch": "Switched", "Move": "Moved",
}

// finished is an operation's title as what has happened.
func finished(title string) string {
	if title == "Set up application credentials" {
		return "Terraform can use your account now"
	}
	first, rest, _ := strings.Cut(title, " ")
	if past, ok := done[first]; ok {
		return past + " " + rest
	}
	return title + ": done"
}

// unfinished is the title of an operation that failed, in part at least.
func unfinished(o desktop.Op) string {
	if o.Status == desktop.OpPartial {
		return o.Title + ": not all of it worked"
	}
	return o.Title + " failed"
}

// settle leaves a page whose subject is gone and chooses a first VM.
func (s *screen) settle() {
	if s.at.vm != "" && s.state.Loaded && s.vm(s.at.vm) == nil && s.at.page != pageForm {
		s.at = place{page: pageWelcome}
	}
	if s.at.page == pageWelcome && len(s.state.VMs) > 0 {
		s.at = place{pageMachine, s.machines()[0].Name, tabOverview} // a running one if there is any
	}
	// A VM that starts or stops changes its place in the sidebar.
	if i := slices.IndexFunc(s.machines(), func(vm desktop.VM) bool { return vm.Name == s.at.vm }); i != s.stood {
		s.stood, s.scroll = i, true
	}
	if id := s.at.term(); id != 0 && !slices.ContainsFunc(s.sessions(s.at.vm), func(t desktop.Terminal) bool { return t.ID == id }) {
		s.at.tab = tabOverview
		if left := s.sessions(s.at.vm); len(left) > 0 {
			s.at.tab = strconv.Itoa(left[len(left)-1].ID)
		} else {
			s.zen = false
		}
	}
}

// loadInfo reads what the state does not say about the VMs, such as their
// passwords, again after every operation, which may have changed it.
func (s *screen) loadInfo() {
	ended := 0
	for _, o := range s.state.Ops {
		if o.Ended != 0 {
			ended++
		}
	}
	fresh := ended == s.opsEnded
	s.opsEnded = ended
	for _, vm := range s.state.VMs {
		if _, ok := s.infos[vm.Name]; ok && fresh {
			continue
		}
		name := vm.Name
		if _, ok := s.infos[name]; !ok {
			s.infos[name] = desktop.VMInfo{} // being read
		}
		go func() {
			info, err := s.svc.VMInfo(name)
			s.post(func() {
				if delete(s.unread, name); err != nil {
					s.unread[name] = sentence(err.Error())
				} else {
					s.infos[name] = info
				}
				s.render()
			})
		}()
	}
}

func (s *screen) vm(name string) *desktop.VM {
	if i := slices.IndexFunc(s.state.VMs, func(vm desktop.VM) bool { return vm.Name == name }); i >= 0 {
		return &s.state.VMs[i]
	}
	return nil
}

// sessions are the terminals on a VM, or on this computer.
func (s *screen) sessions(vm string) []desktop.Terminal {
	var out []desktop.Terminal
	for _, t := range s.state.Terminals {
		if t.VM == vm {
			out = append(out, t)
		}
	}
	return out
}

// running is the operation that keeps a VM or disk busy, or nil.
func (s *screen) running(is func(desktop.Op) bool) *desktop.Op {
	if i := slices.IndexFunc(s.state.Ops, func(o desktop.Op) bool { return o.Status == desktop.OpRunning && is(o) }); i >= 0 {
		return &s.state.Ops[i]
	}
	return nil
}

// changing is the running operation on a VM other than a copy, which leaves it
// free for others.
func (s *screen) changing(vm string) *desktop.Op {
	return s.running(func(o desktop.Op) bool { return o.VM == vm && !o.Copies && !s.asking(o) })
}

// asking is whether an operation has done nothing yet, because it waits for the
// answer to the question on the screen.
func (s *screen) asking(o desktop.Op) bool {
	return s.state.Question != nil && o.Status == desktop.OpRunning && len(s.logs[o.ID]) == 0
}

// lastLine is the newest line of an operation's log.
func (s *screen) lastLine(op int) string {
	for _, l := range slices.Backward(s.logs[op]) {
		if l.Text != "" {
			return l.Text
		}
	}
	return ""
}

func (s *screen) go_(to place) {
	if s.needsSetup() {
		s.nosetup = true // which would cover it
	}
	if to.page == pageMachine {
		if to.tab == "" {
			to.tab = cmp.Or(s.tabs[to.vm], tabOverview)
		}
		s.tabs[to.vm] = to.tab
		if id := to.term(); id != 0 {
			s.last[to.vm] = id
		}
	}
	if to.vm != s.at.vm {
		s.reveal = false
	}
	if to.term() == 0 {
		s.zen = false
	}
	if was := s.at; was != to && (was.page == pageActivity || was.page == pageMachine && was.tab == tabActivity) {
		delete(s.op, was.vm) // next time it starts with the newest
	}
	s.at = to
	s.settle()
	s.clearToasts()
	s.scroll = true
	s.render()
	if id := s.at.term(); id != 0 {
		s.focusTerminal(id)
	} else {
		s.leaveTerminal()
	}
}

// leaveTerminal takes the keyboard from a terminal that is no longer shown, which
// the toolkit does not do, and gives it to the control that stands for the page.
func (s *screen) leaveTerminal() {
	if w, ok := s.ui.Lookup(s.ui.Focused()); !ok || !w.Hidden || !strings.HasPrefix(w.ID, "term-") {
		return
	}
	s.ui.Blur()
	switch s.at.page {
	case pageMachine:
		s.ui.FocusWidget("tab-" + s.at.tab)
	case pageDisks, pageActivity, pageSettings:
		s.ui.FocusWidget("nav-" + s.at.page)
	}
}

// revealVM scrolls the sidebar to the VM shown, once after a change of page and
// not before the list is laid out. It reports whether it did.
func (s *screen) revealVM() bool {
	at, err := s.ui.ScrollState("sidebar-scroll")
	list, ok := s.ui.Lookup("sidebar-scroll")
	if !s.scroll || s.pressed || err != nil || !ok || list.Bounds.H <= 0 {
		return false
	}
	s.scroll = false
	var vms []sidebarVM
	for _, vm := range s.machines() {
		vms = append(vms, s.sidebarVM(vm))
	}
	top, ok := vmTop(vms, s.at.vm)
	if !ok {
		return false
	}
	switch bottom := top + rowHeight + 4; {
	case top < at.Offset.Y:
		return s.ui.ScrollTo("sidebar-scroll", 0, top) == nil
	case bottom > at.Offset.Y+list.Bounds.H:
		return s.ui.ScrollTo("sidebar-scroll", 0, bottom-list.Bounds.H) == nil
	}
	return false
}

func (s *screen) compact() bool { return s.width < compactBelow }

func (s *screen) wide() bool { return s.width >= wideFrom }

// roomBelow is whether a running VM's overview leaves enough of the window for a
// terminal below its cards.
func (s *screen) roomBelow() bool {
	vm := s.vm(s.at.vm)
	if vm == nil || s.at.page != pageMachine || s.at.tab != tabOverview || vm.State != desktop.VMRunning || !s.wide() {
		return false
	}
	return s.height-headerHeight-stripHeight-bannerHeight-cardsHeight(*vm) >= terminalFrom
}

// below is the terminal shown below the overview: the last one used there. It is
// 0 if there is none or no room.
func (s *screen) below() int {
	all := s.sessions(s.at.vm)
	if len(all) == 0 || !s.roomBelow() {
		return 0
	}
	if id := s.last[s.at.vm]; slices.ContainsFunc(all, func(t desktop.Terminal) bool { return t.ID == id }) {
		return id
	}
	return all[len(all)-1].ID
}

// term is the terminal in sight: that of the tab, or the one below the overview.
func (s *screen) term() int { return cmp.Or(s.at.term(), s.below()) }

// render brings every region up to date. It is cheap when nothing changed. While
// a control is pressed it does nothing, and runs again after that: the click would
// be lost if the control were replaced or moved away from under the pointer.
func (s *screen) render() {
	if s.ui == nil || s.pressed {
		return
	}
	setup := s.needsSetup()
	term := s.at.term() != 0 && !setup
	s.show("sidebar", !setup && !s.zen)
	s.show("notice", !setup && !s.zen)
	s.show("header", !setup && !s.zen)
	s.show("strip", !setup && s.at.page == pageMachine)
	s.show("banner", !setup && s.at.page == pageMachine && !s.zen)
	below := !setup && s.below() != 0
	s.show("page", !term)
	s.show("terms", term || below)
	if w, ok := s.ui.Lookup("page"); ok && w.Flex != nil { // it leaves the rest to a terminal below it
		w.Flex.Grow, w.Flex.NoShrink = 1, below
		if below {
			w.Flex.Grow = 0
		}
	}

	if setup {
		s.renderSetup()
	} else {
		s.renderNotice()
		s.renderHeader()
		s.renderStrip()
		s.renderBanner()
		s.renderPage()
		s.renderSidebar() // last, because Activity clears its mark
	}
	s.renderFind()
	s.renderQuestion()
	s.layoutTerminals()
	if v := s.ui.Viewport; s.rebuilt && v.W > 0 && v.H > 0 {
		// What is new has no size until then, and a press before the next frame
		// would miss it.
		s.log.moved = true // the layout may move it, which is not the user's doing
		if err := s.ui.Layout(v); err != nil {
			log.Print("layout: ", err)
		}
		s.followLog()
	}
	s.rebuilt = false
}

func (s *screen) show(id string, yes bool) {
	if w, ok := s.ui.Lookup(id); ok {
		w.Hidden = !yes
	}
}

func (s *screen) renderPage() {
	switch s.at.page {
	case pageMachine:
		switch s.at.tab {
		case tabFiles:
			s.renderFiles()
		case tabActivity:
			s.renderActivity(s.at.vm)
		case tabOverview:
			s.renderOverview()
		}
	case pageForm:
		s.renderForm()
	case pageDisks:
		s.renderDisks()
	case pageActivity:
		s.renderActivity("")
	case pageSettings:
		s.renderSettings()
	default:
		s.renderWelcome()
	}
}

// update runs before each frame and reports whether it changed anything.
func (s *screen) update() bool {
	changed := false
	if v := s.ui.Viewport; v.W > 0 && v.H > 0 && (v.W != s.width || v.H != s.height) {
		layout := func() [3]bool { return [3]bool{s.compact(), s.wide(), s.roomBelow()} }
		was := layout()
		s.width, s.height = v.W, v.H
		if was != layout() {
			s.render()
			changed = true
		}
	}
	changed = s.revealVM() || changed
	changed = s.followLog() || changed
	changed = s.fit() || changed
	s.readShown()
	return changed
}
