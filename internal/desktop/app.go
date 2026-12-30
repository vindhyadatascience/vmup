// Package desktop is the desktop app without its windows: it runs core's
// operations in the background, keeps the state the user interface shows, and
// says when that changes. cmd/vmup-fluid and cmd/vmup-app put a window and a tray
// icon on it.
package desktop

import (
	"context"
	"errors"
	"os/exec"
	"slices"
	"sync"
	"time"

	"github.com/vindhyadatascience/vmup/internal/core"
	"github.com/vindhyadatascience/vmup/internal/pty"
)

// Names of the events App emits.
const (
	EventState = "state" // data: State
	EventLines = "lines" // data: []Line, new or redrawn lines of the operations' logs
	EventTerm  = "term"  // data: pty.Output, what a terminal in the app shows
)

// How often App looks for changes made elsewhere. Reading the VMs takes a few
// requests to Google Cloud, reading the tunnels only local files.
const (
	refreshVisible  = 30 * time.Second
	refreshHidden   = 5 * time.Minute
	refreshChanging = 5 * time.Second // while a VM is starting or stopping
	refreshTunnels  = 3 * time.Second

	// publishDelay gathers changes that come in quick succession.
	publishDelay = 40 * time.Millisecond
)

// maxOps is how many operations are kept in the activity list.
const maxOps = 30

// Hooks connect App to the program around it. All but Emit may be nil. None
// may call back into App before returning, except from another goroutine.
type Hooks struct {
	// Emit sends an event to the user interface.
	Emit func(name string, data any)
	// StateChanged receives every state that is emitted, one at a time.
	StateChanged func(State)
	// Show brings the window to the front, because there is a question in it.
	Show func()
	// OpenURL opens a URL in the user's browser.
	OpenURL func(url string) error
	// Quit ends the program.
	Quit func()

	// LoginCommand and OpenTerminal replace what logs in to Google Cloud and
	// what opens a terminal window; an empty ID means the preferred terminal.
	// nil means the real thing.
	LoginCommand func(core.AuthKind) *exec.Cmd
	OpenTerminal func(id string, cmd *exec.Cmd) error
	// SSHCommand replaces what connects a terminal in the app to a VM.
	SSHCommand func(vm string) (*exec.Cmd, error)
}

// App is the service the user interface calls. Methods
// that start an operation return its ID at once; how it goes shows up in the
// state and the log lines. Those that take a context look something up first
// and may take a few seconds.
type App struct {
	core    *core.Core // for reading, and as a template for each operation's Core
	version string
	hooks   Hooks

	// Replaced in tests.
	loginCommand func(core.AuthKind) *exec.Cmd
	importEnv    func(context.Context)
	openTerminal func(id string, cmd *exec.Cmd) error
	sshCommand   func(vm string) (*exec.Cmd, error)

	ctx    context.Context
	cancel context.CancelFunc
	kick   chan struct{} // asks for a refresh
	dirty  chan struct{} // asks for an emit
	wg     sync.WaitGroup
	ptys   *pty.Manager // the terminals in state.Terminals

	mu       sync.Mutex
	state    State // Ops and Question are filled in by snapshot
	ops      []*operation
	pending  []Line // log lines not yet emitted
	asked    []*question
	dirPlan  *DataDirPlan // what PlanDataDir said last
	nextID   int
	visible  bool
	readAt   time.Time // when the VMs were last read
	opsEnded int       // counts operations that may have changed VMs

	closing    map[int]bool // terminals about whose closing there is a question
	askingQuit bool         // ConfirmQuit's question is up
	quitting   bool         // and was answered with yes
}

// New returns an App driving c, whose Events and Confirm it does not use.
func New(c *core.Core, version string, hooks Hooks) *App {
	a := &App{
		core:         c,
		version:      version,
		hooks:        hooks,
		loginCommand: core.LoginCommand,
		importEnv:    importShellEnv,
		sshCommand:   core.SSHCommand,
		closing:      map[int]bool{},
		kick:         make(chan struct{}, 1),
		dirty:        make(chan struct{}, 1),
	}
	if hooks.LoginCommand != nil {
		a.loginCommand = hooks.LoginCommand
	}
	a.ctx, a.cancel = context.WithCancel(context.Background())
	a.openTerminal = hooks.OpenTerminal
	if a.openTerminal == nil {
		a.openTerminal = func(id string, cmd *exec.Cmd) error {
			_, err := core.OpenTerminal(a.ctx, id, cmd)
			return err
		}
	}
	if hooks.SSHCommand != nil {
		a.sshCommand = hooks.SSHCommand
	}
	a.ptys = pty.NewManager(a.terminalOutput, a.terminalEnded)
	a.state = State{Version: version, VMs: []VM{}, Disks: []DataDisk{}, Terminals: []Terminal{}, Settings: readSettings()}
	return a
}

// Start begins watching the VMs and tunnels.
//
//wails:ignore
func (a *App) Start() {
	go a.publishLoop()
	a.wg.Add(2)
	go func() { defer a.wg.Done(); a.refreshLoop() }()
	go func() { defer a.wg.Done(); a.tunnelLoop() }()
}

// Stop cancels what is running, closes the terminals in the app and gives it all
// a moment to end. Tunnels stay up.
// It does not insist: a Hook may be waiting for the very thread Stop is called on.
//
//wails:ignore
func (a *App) Stop() {
	a.mu.Lock() // so that nothing is added to wg from here on
	a.cancel()
	a.mu.Unlock()
	done := make(chan struct{})
	go func() {
		a.ptys.CloseAll(time.Second)
		a.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
	}
}

// SetVisible tells App whether its window is on screen; it checks for changes
// less often while it is not.
//
//wails:ignore
func (a *App) SetVisible(visible bool) {
	a.mu.Lock()
	a.visible = visible
	stale := visible && time.Since(a.readAt) > refreshVisible/2
	a.mu.Unlock()
	if stale {
		a.Refresh()
	}
}

// State returns the current state. Later ones come as EventState.
func (a *App) State() State {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.snapshot()
}

// Lines returns the logs of all operations so far. Later lines come as
// EventLines.
func (a *App) Lines() []Line {
	a.mu.Lock()
	defer a.mu.Unlock()
	lines := []Line{}
	for _, o := range a.ops {
		lines = append(lines, o.lines...)
	}
	return lines
}

// Refresh checks the prerequisites, VMs and tunnels again.
func (a *App) Refresh() {
	select {
	case a.kick <- struct{}{}:
	default: // one is due already
	}
}

// OpenTunnel opens the service behind one of a VM's tunnels in the browser.
func (a *App) OpenTunnel(vm, local string) error {
	for _, t := range a.core.VMTunnels(vm) {
		if t.Local == local && t.URL() != "" {
			return a.openURL(t.URL())
		}
	}
	return errors.New("there is no tunnel on port " + local)
}

// InstallURL explains how to install the gcloud CLI.
const InstallURL = "https://cloud.google.com/sdk/docs/install"

// OpenInstallPage opens InstallURL in the browser.
func (a *App) OpenInstallPage() error { return a.openURL(InstallURL) }

func (a *App) openURL(url string) error {
	if a.hooks.OpenURL == nil {
		return errors.New("cannot open a browser")
	}
	return a.hooks.OpenURL(url)
}

// change edits the state under the lock and has it emitted.
func (a *App) change(edit func()) {
	a.mu.Lock()
	edit()
	a.mu.Unlock()
	a.publish()
}

func (a *App) publish() {
	select {
	case a.dirty <- struct{}{}:
	default:
	}
}

// publishLoop is the only one to emit, so events go out in order.
func (a *App) publishLoop() {
	for {
		select {
		case <-a.ctx.Done():
			return
		case <-a.dirty:
		}
		select {
		case <-a.ctx.Done():
			return
		case <-time.After(publishDelay):
		}
		// Whatever comes in from here on sets dirty again.
		a.mu.Lock()
		a.state.Seq++
		st, lines := a.snapshot(), a.pending
		a.pending = nil
		a.mu.Unlock()
		if len(lines) > 0 {
			a.hooks.Emit(EventLines, lines)
		}
		a.hooks.Emit(EventState, st)
		if a.hooks.StateChanged != nil {
			a.hooks.StateChanged(st)
		}
	}
}

// snapshot copies the state; the caller holds a.mu. Nothing changes a VM in
// place, so copying the slice is enough.
func (a *App) snapshot() State {
	st := a.state
	st.VMs = slices.Clone(a.state.VMs)
	st.Disks = slices.Clone(a.state.Disks)
	st.Terminals = slices.Clone(a.state.Terminals)
	st.Ops = make([]Op, 0, len(a.ops))
	for _, o := range slices.Backward(a.ops) {
		op := o.Op
		op.asking = o.Status == OpRunning && len(o.lines) == 0 && len(a.asked) > 0
		st.Ops = append(st.Ops, op)
	}
	if len(a.asked) > 0 {
		q := a.asked[0].Question
		st.Question = &q
	}
	return st
}

func (a *App) refreshLoop() {
	a.importEnv(a.ctx)
	for a.ctx.Err() == nil {
		a.refresh()
		select {
		case <-a.ctx.Done():
		case <-a.kick:
		case <-time.After(a.refreshInterval()):
		}
	}
}

func (a *App) refreshInterval() time.Duration {
	a.mu.Lock()
	defer a.mu.Unlock()
	if slices.ContainsFunc(a.state.VMs, func(vm VM) bool { return vm.State == VMChanging }) {
		return refreshChanging
	}
	if a.visible {
		return refreshVisible
	}
	return refreshHidden
}

func (a *App) refresh() {
	a.change(func() { a.state.Refreshing = true })
	defer a.change(func() { a.state.Refreshing = false })

	a.mu.Lock()
	ready := a.state.Preflight != nil && a.state.Preflight.Ready
	a.mu.Unlock()
	if !ready {
		a.checkPreflight()
	}

	if failed := a.readAll(); failed && ready {
		a.checkPreflight() // the login may have expired
	}
}

// readAll brings the VMs and disks up to date and reports whether any of them
// could not be read. If an operation ends meanwhile the result may be out of
// date and is dropped, since the operation reads them again.
func (a *App) readAll() (failed bool) {
	a.mu.Lock()
	began := a.opsEnded
	a.mu.Unlock()

	var disks []core.Disk
	var disksErr error
	done := make(chan struct{})
	go func() {
		defer close(done)
		disks, disksErr = a.core.ListDisks(a.ctx)
	}()
	vms, err := a.core.ListVMs(a.ctx)
	<-done
	if err != nil || disksErr != nil {
		return false // only if a.ctx is done
	}

	vmList := make([]VM, len(vms))
	for i, vm := range vms {
		vmList[i] = newVM(vm)
		failed = failed || vm.StatusErr != nil
	}
	diskList := make([]DataDisk, len(disks))
	for i, d := range disks {
		diskList[i] = newDataDisk(d)
		failed = failed || d.StatusErr != nil
	}
	a.change(func() {
		if a.opsEnded == began {
			a.state.VMs, a.state.Disks = vmList, diskList
			a.state.Settings = readSettings()
			a.state.Loaded = true
			a.readAt = time.Now()
		}
	})
	return failed
}

func (a *App) checkPreflight() {
	r, err := a.core.Preflight(a.ctx)
	if err != nil {
		return
	}
	if !r.GCloudInstalled {
		// It may have been installed since, in a directory new to PATH.
		a.importEnv(a.ctx)
		if r, err = a.core.Preflight(a.ctx); err != nil {
			return
		}
	}
	a.change(func() {
		a.state.Preflight = &Preflight{
			GCloudInstalled: r.GCloudInstalled,
			LoggedIn:        r.LoggedIn,
			ADC:             r.ADC,
			Ready:           r.Err() == nil,
		}
	})
}

// tunnelLoop follows the tunnels every vmup process opens and closes.
func (a *App) tunnelLoop() {
	for {
		select {
		case <-a.ctx.Done():
			return
		case <-time.After(refreshTunnels):
		}
		a.refreshTunnels()
	}
}

func (a *App) refreshTunnels() {
	live, err := a.core.ListTunnels(a.ctx)
	if err != nil {
		return
	}
	byVM := make(map[string][]core.Tunnel)
	for _, t := range live {
		byVM[t.VM] = append(byVM[t.VM], t)
	}
	changed := false
	a.mu.Lock()
	for i, vm := range a.state.VMs {
		if ports := mergePorts(vm.configured, vm.portNames, byVM[vm.Name]); !slices.Equal(ports, vm.Ports) {
			a.state.VMs[i].Ports = ports
			changed = true
		}
	}
	a.mu.Unlock()
	if changed {
		a.publish()
	}
}
