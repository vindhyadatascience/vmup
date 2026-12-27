//go:build !linux || desktop

package main

import (
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
	"github.com/wailsapp/wails/v3/pkg/fluidui/window"

	"github.com/vindhyadatascience/vmup/internal/desktop"
	"github.com/vindhyadatascience/vmup/internal/pty"
)

// screen is the window's content and what it knows of the app's state. The
// properties may be set from any goroutine; everything else in it belongs to
// the UI goroutine unless it says otherwise.
type screen struct {
	svc *desktop.App

	state    *fluidui.Property[desktop.State]
	selected *fluidui.Property[desktop.VM] // the VM chosen in the list
	active   *fluidui.Property[string]     // the terminal shown, by ID

	// The confirmation the window asks for itself, before starting or stopping.
	confirmOpen  *fluidui.Property[bool]
	confirmTitle *fluidui.Property[string]
	confirmText  *fluidui.Property[string]
	confirmLabel *fluidui.Property[string]
	confirmed    func() // runs if the user says yes

	toasts *fluidui.Toaster

	mu    sync.Mutex // guards view for other goroutines
	view  *window.View
	ui    *fluidui.UI // view.UI, for the UI goroutine
	terms map[int]*termView
}

func newScreen() *screen {
	return &screen{
		state:        fluidui.NewProperty(desktop.State{}),
		selected:     fluidui.NewProperty(desktop.VM{}),
		active:       fluidui.NewProperty(""),
		confirmOpen:  fluidui.NewProperty(false),
		confirmTitle: fluidui.NewProperty(""),
		confirmText:  fluidui.NewProperty(""),
		confirmLabel: fluidui.NewProperty("OK"),
		terms:        map[int]*termView{},
	}
}

// attach is called with the window's view before its first frame.
func (s *screen) attach(v *window.View) {
	s.mu.Lock()
	s.view, s.ui = v, v.UI
	s.mu.Unlock()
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

// setState takes a new state from the app, on any goroutine.
func (s *screen) setState(st desktop.State) {
	s.state.Set(st)
	s.post(func() { s.syncTerminals(st) })
}

// output takes a terminal's output from the PTY manager, on its goroutine.
func (s *screen) output(out pty.Output) {
	s.post(func() {
		if t := s.terms[out.ID]; t != nil {
			t.output(out)
		}
	})
}

// current is the chosen VM as the latest state has it.
func current(st desktop.State, chosen desktop.VM) (desktop.VM, bool) {
	i := slices.IndexFunc(st.VMs, func(vm desktop.VM) bool { return vm.Name == chosen.Name })
	if i < 0 {
		return desktop.VM{}, false
	}
	return st.VMs[i], true
}

func tone(vm desktop.VM) fluidui.Tone {
	switch vm.State {
	case desktop.VMRunning:
		return fluidui.ToneSuccess
	case desktop.VMChanging:
		return fluidui.ToneWarning
	case desktop.VMStopped:
		return fluidui.ToneMuted
	}
	return fluidui.ToneDestructive
}

func (s *screen) content() fluidui.Element {
	vms := fluidui.Computed(s.state, func(st desktop.State) []desktop.VM { return st.VMs })
	vm := fluidui.Computed2(s.state, s.selected, func(st desktop.State, chosen desktop.VM) desktop.VM {
		vm, _ := current(st, chosen)
		return vm
	})
	text := func(f func(desktop.VM) string) fluidui.Ref[string] { return fluidui.Computed(vm, f) }
	can := func(f func(desktop.VM) bool) fluidui.Ref[bool] {
		return fluidui.Computed(vm, func(vm desktop.VM) bool { return vm.Name != "" && f(vm) })
	}

	header := fluidui.FlexRow(
		fluidui.Text("Virtual machines").Weight(600).Grow(1),
		fluidui.NewSpinner().ID("refreshing").BindVisible(fluidui.Computed(s.state, func(st desktop.State) bool { return st.Refreshing })),
		fluidui.Button("").Icon(lucide.RefreshCw.Name()).Variant(fluidui.Ghost).Small().AccessibleName("Refresh").
			WithTooltip("Refresh").ID("refresh").OnClick(s.svc.Refresh),
	).ID("list-header").Align(fluidui.AlignCenter).Gap(6).Padding(36, 8, 4, 8).WindowDrag()

	list := fluidui.List(vms, func(vm desktop.VM) fluidui.Element {
		return fluidui.FlexRow(
			fluidui.NewStatusDot(fluidui.StatusDotProps{Tone: tone(vm), Pulse: vm.State == desktop.VMChanging}).ID("dot"),
			fluidui.FlexColumn(
				fluidui.Text(vm.Name).ID("name").Weight(500).Truncate(),
				fluidui.Text(strings.ToLower(vm.Status)+" · "+vm.Zone).ID("detail").Muted().FontSize(12).Truncate(),
			).ID("text").Grow(1),
		).Align(fluidui.AlignCenter).Gap(10).Padding(4, 0)
	}).Key(func(vm desktop.VM) string { return vm.Name }).Select(s.selected).ID("vms")

	emptyText := fluidui.Computed(s.state, func(st desktop.State) string {
		switch {
		case !st.Loaded:
			return "Reading the VMs…"
		case len(st.VMs) == 0:
			return "There are no VMs yet."
		}
		return ""
	})
	empty := fluidui.Text("").ID("vms-empty").Muted().Padding(8).BindText(emptyText).
		BindVisible(fluidui.Computed(emptyText, func(t string) bool { return t != "" }))

	sidebar := fluidui.FlexColumn(
		header,
		empty,
		list.Grow(1),
		fluidui.Button("Shell on this computer").Icon(lucide.SquareTerminal.Name()).Variant(fluidui.Outline).ID("open-shell").
			Do(func() error { _, err := s.svc.OpenShell(); return err }).Fluid(),
	).ID("sidebar").Gap(8).Padding(0, 8, 12, 8).Fill()

	field := func(id, label string, f func(desktop.VM) string) fluidui.Element {
		return fluidui.FlexRow(
			fluidui.Text(label).ID(id+"-label").Muted().Width(fluidui.Px(110)),
			fluidui.Text("").ID(id).BindText(text(f)).Truncate(),
		).ID(id + "-row").Gap(12)
	}
	details := fluidui.FlexColumn(
		fluidui.Text("").ID("vm-name").FontSize(22).Weight(600).
			BindText(text(func(vm desktop.VM) string {
				if vm.Name == "" {
					return "Choose a VM"
				}
				return vm.Name
			})),
		fluidui.FlexRow(
			field("vm-status", "Status", func(vm desktop.VM) string { return vm.Status }),
			field("vm-machine", "Machine", func(vm desktop.VM) string { return vm.MachineType }),
		).ID("facts-1").Gap(32),
		fluidui.FlexRow(
			field("vm-zone", "Zone", func(vm desktop.VM) string { return vm.Project + " / " + vm.Zone }),
			field("vm-ports", "Tunnels", func(vm desktop.VM) string { return ports(vm) }),
		).ID("facts-2").Gap(32),
		fluidui.FlexRow(
			fluidui.Button("Start").Icon(lucide.Play.Name()).ID("start").
				BindEnabled(can(func(vm desktop.VM) bool { return vm.State == desktop.VMStopped })).
				OnClick(func() { s.confirmVM("Start", s.svc.StartVM) }),
			fluidui.Button("Stop").Icon(lucide.Square.Name()).Variant(fluidui.Outline).ID("stop").
				BindEnabled(can(func(vm desktop.VM) bool { return vm.State == desktop.VMRunning })).
				OnClick(func() { s.confirmVM("Stop", s.svc.StopVM) }),
			fluidui.Button("Open terminal").Icon(lucide.Terminal.Name()).Variant(fluidui.Secondary).ID("ssh").
				BindEnabled(can(func(vm desktop.VM) bool { return vm.State == desktop.VMRunning })).
				Do(func() error {
					name := s.selected.Get().Name
					_, err := s.svc.OpenVMTerminal(name)
					return err
				}),
		).ID("actions").Gap(8),
		fluidui.Text("").ID("last-op").Muted().FontSize(12).BindText(fluidui.Computed(s.state, lastOp)),
	).ID("details").Gap(10).Padding(36, 20, 12, 20).WindowDrag()

	termTabs := fluidui.Select().Placeholder("No terminal").ID("term-tabs").Width(fluidui.Px(280)).
		BindOptions(fluidui.Computed(s.state, func(st desktop.State) []fluidui.SelectOption {
			opts := make([]fluidui.SelectOption, 0, len(st.Terminals))
			for _, t := range st.Terminals {
				label := t.Title
				if !t.Running {
					label += fmt.Sprintf(" (ended, %d)", t.ExitCode)
				}
				opts = append(opts, fluidui.SelectOption{Value: fmt.Sprint(t.ID), Label: label})
			}
			return opts
		})).BindValue(s.active)
	activeTerm := func(f func(desktop.Terminal) bool) fluidui.Ref[bool] {
		return fluidui.Computed2(s.state, s.active, func(st desktop.State, id string) bool {
			i := slices.IndexFunc(st.Terminals, func(t desktop.Terminal) bool { return fmt.Sprint(t.ID) == id })
			return i >= 0 && f(st.Terminals[i])
		})
	}
	termBar := fluidui.FlexRow(
		termTabs,
		fluidui.FlexRow().ID("term-gap").Grow(1),
		fluidui.Button("Reopen").Icon(lucide.RotateCcw.Name()).Variant(fluidui.Ghost).Small().ID("term-reopen").
			BindVisible(activeTerm(func(t desktop.Terminal) bool { return !t.Running })).
			Do(func() error { _, err := s.svc.ReopenTerminal(s.activeID()); return err }),
		fluidui.Button("").Icon(lucide.X.Name()).Variant(fluidui.Ghost).Small().AccessibleName("Close terminal").ID("term-close").
			BindVisible(activeTerm(func(desktop.Terminal) bool { return true })).
			OnClick(func() { s.svc.CloseTerminal(s.activeID()) }),
	).ID("term-bar").Align(fluidui.AlignCenter).Gap(6).Padding(0, 12)
	terminals := fluidui.FlexColumn(
		termBar,
		fluidui.Text("Open a terminal on a running VM, or a shell on this computer.").ID("terms-empty").Muted().Padding(12, 20).
			BindVisible(fluidui.Computed(s.state, func(st desktop.State) bool { return len(st.Terminals) == 0 })),
		fluidui.FlexColumn().ID("terms").Grow(1).MinHeight(fluidui.Px(0)).Padding(4, 12, 12, 12),
	).ID("terminals").Gap(6).Grow(1).MinHeight(fluidui.Px(0))

	main := fluidui.FlexColumn(details, fluidui.NewSeparator().ID("rule"), terminals).ID("main").Fill()

	return fluidui.FlexColumn(
		fluidui.NewResizable(fluidui.ResizableProps{
			Options: fluidui.ResizableOptions{
				WithHandle: true,
				Panels:     map[string]fluidui.ResizablePanelOptions{"sidebar": {Size: 26, MinSize: 18, MaxSize: 45}},
			},
		}, sidebar, main).ID("split").Fill(),
		s.confirmDialog(),
		s.questionDialog(),
		fluidui.NewToaster(fluidui.ToasterOptions{}).ID("toasts").Into(&s.toasts),
	).ID("root").Fill()
}

func ports(vm desktop.VM) string {
	if len(vm.Ports) == 0 {
		return "none"
	}
	var b []string
	for _, p := range vm.Ports {
		mark := ""
		if p.Up {
			mark = " ●"
		}
		b = append(b, p.Local+"→"+p.Remote+mark)
	}
	return strings.Join(b, ", ")
}

func lastOp(st desktop.State) string {
	if len(st.Ops) == 0 {
		return ""
	}
	op := st.Ops[0]
	line := op.Title + ": " + string(op.Status)
	if op.Message != "" {
		line += " — " + op.Message
	}
	return line
}

// confirmVM asks before starting or stopping the chosen VM. The React app does
// not ask for these; the spike does, to try the toolkit's dialogs.
func (s *screen) confirmVM(verb string, do func(string) (int, error)) {
	name := s.selected.Get().Name
	if name == "" {
		return
	}
	s.confirmTitle.Set(verb + " " + name + "?")
	if verb == "Stop" {
		s.confirmText.Set("Its tunnels close, and programs running on it end. Its disks are kept.")
	} else {
		s.confirmText.Set("Google Cloud charges for it while it runs.")
	}
	s.confirmLabel.Set(verb)
	s.confirmed = func() {
		if _, err := do(name); err != nil && s.toasts != nil {
			_, _ = s.toasts.Add(fluidui.ToastOptions{Title: "Could not " + strings.ToLower(verb) + " " + name, Description: err.Error(), Variant: fluidui.Destructive})
		}
	}
	s.confirmOpen.Set(true)
}

func (s *screen) confirmDialog() fluidui.Element {
	return fluidui.NewAlertDialog(fluidui.AlertDialogProps{
		Options: fluidui.AlertDialogOptions{CancelID: "confirm-cancel", FooterID: "confirm-footer"},
	},
		fluidui.FlexRow(
			fluidui.Button("Cancel").Variant(fluidui.Outline).CloseTarget("confirm").ID("confirm-cancel"),
			fluidui.Button("").BindText(s.confirmLabel).CloseTarget("confirm").ID("confirm-ok").OnClick(func() {
				if f := s.confirmed; f != nil {
					s.confirmed = nil
					go f()
				}
			}),
		).ID("confirm-footer").Gap(8),
	).ID("confirm").BindOpen(s.confirmOpen).BindTitle(s.confirmTitle).BindDescription(s.confirmText)
}

// questionDialog shows the questions the app itself asks, such as before
// closing a terminal that is still connected.
func (s *screen) questionDialog() fluidui.Element {
	q := fluidui.Computed(s.state, func(st desktop.State) desktop.Question {
		if st.Question == nil {
			return desktop.Question{}
		}
		return *st.Question
	})
	answered := 0
	answer := func(yes bool) {
		id := s.state.Get().Question
		if id != nil && id.ID != answered {
			answered = id.ID
			go s.svc.Answer(id.ID, yes)
		}
	}
	open := fluidui.Mapped(q, func(q desktop.Question) bool { return q.ID != 0 }, func(open bool) desktop.Question {
		if !open {
			answer(false)
		}
		return desktop.Question{}
	})
	return fluidui.NewAlertDialog(fluidui.AlertDialogProps{
		Options: fluidui.AlertDialogOptions{CancelID: "question-cancel", FooterID: "question-footer"},
	},
		fluidui.FlexRow(
			fluidui.Button("Cancel").Variant(fluidui.Outline).ID("question-cancel").OnClick(func() { answer(false) }),
			fluidui.Button("").Variant(fluidui.Destructive).ID("question-ok").
				BindText(fluidui.Computed(q, func(q desktop.Question) string { return q.Confirm })).
				OnClick(func() { answer(true) }),
		).ID("question-footer").Gap(8),
	).ID("question").BindOpen(open).
		BindTitle(fluidui.Computed(q, func(q desktop.Question) string { return q.Title })).
		BindDescription(fluidui.Computed(q, func(q desktop.Question) string { return q.Text }))
}

func (s *screen) activeID() int {
	var id int
	fmt.Sscan(s.active.Get(), &id)
	return id
}
