package desktop

import (
	"context"
	"errors"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vindhyadatascience/vmup/internal/config"
	"github.com/vindhyadatascience/vmup/internal/core"
	"github.com/vindhyadatascience/vmup/internal/gcloud"
	"github.com/vindhyadatascience/vmup/internal/pty"
)

// fakeGCloud panics on anything not faked.
type fakeGCloud struct {
	core.GCloud
	mu      sync.Mutex
	noAuth  bool
	status  map[string]string // by VM name
	readErr error
	stopErr error
	ssh     func(ctx context.Context) error
	disks   map[string]gcloud.DiskInfo
	calls   []string // that change something
	copy    func(ctx context.Context, out io.Writer) error
	imgErr  error // from Images
}

func (g *fakeGCloud) Installed() bool { return true }
func (g *fakeGCloud) HasAuth(context.Context) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return !g.noAuth
}
func (g *fakeGCloud) HasADC(context.Context) bool { return true }
func (g *fakeGCloud) InstanceStatus(_ context.Context, cfg config.Config) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.status[cfg.VMName]
}
func (g *fakeGCloud) set(vm, status string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.status[vm] = status
}
func (g *fakeGCloud) StartInstance(_ context.Context, cfg config.Config) error {
	g.set(cfg.VMName, "RUNNING")
	return nil
}
func (g *fakeGCloud) StopInstance(_ context.Context, cfg config.Config) error {
	if g.stopErr != nil {
		return g.stopErr
	}
	g.set(cfg.VMName, "TERMINATED")
	return nil
}
func (g *fakeGCloud) WaitForSSH(ctx context.Context, _ config.Config, _ time.Duration, _ func(int, time.Duration)) error {
	if g.ssh != nil {
		return g.ssh(ctx)
	}
	return nil
}
func (g *fakeGCloud) Instances(context.Context, string) (map[string]gcloud.InstanceInfo, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.readErr != nil {
		return nil, g.readErr
	}
	out := map[string]gcloud.InstanceInfo{}
	for name, s := range g.status {
		out[name] = gcloud.InstanceInfo{Status: s}
	}
	return out, nil
}
func (g *fakeGCloud) Disks(context.Context, string) (map[string]gcloud.DiskInfo, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return maps.Clone(g.disks), nil
}

type fakeTerraform struct {
	core.Terraform
	mu   sync.Mutex
	runs []string
	err  error // from Apply
}

func (*fakeTerraform) InstalledPath() string                           { return "" }
func (*fakeTerraform) EnsureInstalled(context.Context) (string, error) { return "terraform", nil }
func (tf *fakeTerraform) Open(dir, _ string, _ io.Writer) (core.Workspace, error) {
	return &fakeWorkspace{tf, filepath.Base(dir)}, nil
}

type fakeWorkspace struct {
	tf   *fakeTerraform
	name string
}

func (w *fakeWorkspace) run(what string) error {
	w.tf.mu.Lock()
	defer w.tf.mu.Unlock()
	w.tf.runs = append(w.tf.runs, what+" "+w.name)
	if what == "apply" {
		return w.tf.err
	}
	return nil
}
func (w *fakeWorkspace) Init(context.Context) error                   { return nil }
func (w *fakeWorkspace) Apply(context.Context) error                  { return w.run("apply") }
func (w *fakeWorkspace) Destroy(context.Context) error                { return w.run("destroy") }
func (w *fakeWorkspace) Import(context.Context, string, string) error { return w.run("import") }

type fakeTunnels struct {
	core.TunnelManager
	mu   sync.Mutex
	up   map[string]map[string]int
	fail string // the local port that cannot be opened
}

func (t *fakeTunnels) Refresh() {}
func (t *fakeTunnels) StartTunnel(cfg config.Config, pp config.PortPair) error {
	if pp.Local == t.fail {
		return errors.New("port in use")
	}
	t.set(cfg.VMName, pp.Local+":"+pp.Remote)
	return nil
}
func (t *fakeTunnels) set(vm, key string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.up[vm] == nil {
		t.up[vm] = map[string]int{}
	}
	t.up[vm][key] = 42
}
func (t *fakeTunnels) StopTunnel(vm string, pp config.PortPair) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.up[vm], pp.Local+":"+pp.Remote)
}
func (t *fakeTunnels) StopAll(vm string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.up, vm)
}
func (t *fakeTunnels) ActivePIDsForVM(vm string) map[string]int {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := map[string]int{}
	for k, v := range t.up[vm] {
		out[k] = v
	}
	return out
}

type env struct {
	*App
	t      *testing.T
	g      *fakeGCloud
	tf     *fakeTerraform
	tun    *fakeTunnels
	states chan State
	opened chan string
	quit   chan bool
	terms  chan pty.Output
	mu     sync.Mutex
	lines  map[int][]string // by operation, as the user interface builds them
	shown  atomic.Int32
}

// setup starts an App over fakes with VMs "a", running, and "b", stopped.
func setup(t *testing.T) *env {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, name := range []string{"a", "b"} {
		err := config.WriteTFVars(filepath.Join(config.ProjectDir(name), "terraform.tfvars"), config.Config{
			VMName: name, ProjectID: "proj", Zone: "us-central1-a", MachineType: "e2-small", PortMapping: "8787:8787,8888:80",
			Username: "u", UserDomain: "example.com", Password: "secret", Timestamp: "t", Region: "us-central1",
			Image: "debian", ImageProject: "images", BootDiskSize: "20",
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	e := &env{
		t:      t,
		g:      &fakeGCloud{status: map[string]string{"a": "RUNNING", "b": "TERMINATED"}},
		tf:     &fakeTerraform{},
		tun:    &fakeTunnels{up: map[string]map[string]int{}},
		states: make(chan State, 1000),
		opened: make(chan string, 10),
		quit:   make(chan bool, 1),
		terms:  make(chan pty.Output, 1000),
		lines:  map[int][]string{},
	}
	e.App = New(&core.Core{GCloud: e.g, Terraform: e.tf, Tunnels: e.tun, FrontEnd: "app"}, "test", Hooks{
		Emit: func(name string, data any) {
			if name == EventTerm {
				e.terms <- data.(pty.Output)
			}
			if name != EventLines {
				return
			}
			e.mu.Lock()
			defer e.mu.Unlock()
			for _, l := range data.([]Line) {
				for len(e.lines[l.Op]) <= l.Index {
					e.lines[l.Op] = append(e.lines[l.Op], "")
				}
				e.lines[l.Op][l.Index] = l.Text
			}
		},
		StateChanged: func(st State) { e.states <- st },
		Show:         func() { e.shown.Add(1) },
		OpenURL:      func(url string) error { e.opened <- url; return nil },
		Quit:         func() { e.quit <- true },
	})
	e.importEnv = func(context.Context) {}
	e.Start()
	t.Cleanup(e.Stop)
	e.wait("VMs", func(st State) bool { return st.Loaded && st.Preflight != nil })
	return e
}

// wait returns the first state emitted that satisfies ok.
func (e *env) wait(what string, ok func(State) bool) State {
	e.t.Helper()
	timeout := time.After(10 * time.Second)
	for {
		select {
		case st := <-e.states:
			if ok(st) {
				return st
			}
		case <-timeout:
			e.t.Fatalf("timed out waiting for %s; state is %+v", what, e.State())
		}
	}
}

func (e *env) ended(id int, err error) (Op, State) {
	e.t.Helper()
	if err != nil {
		e.t.Fatal(err)
	}
	var op Op
	st := e.wait("operation to end", func(st State) bool {
		op = findOp(st, id)
		return op.Ended != 0
	})
	return op, st
}

func (e *env) question() Question {
	e.t.Helper()
	return *e.wait("question", func(st State) bool { return st.Question != nil }).Question
}

func findOp(st State, id int) Op {
	i := slices.IndexFunc(st.Ops, func(o Op) bool { return o.ID == id })
	if i < 0 {
		return Op{}
	}
	return st.Ops[i]
}

func find(st State, name string) VM {
	i := slices.IndexFunc(st.VMs, func(vm VM) bool { return vm.Name == name })
	return st.VMs[i]
}

func TestInitialState(t *testing.T) {
	e := setup(t)
	st := e.State()
	if st.Version != "test" || !st.Preflight.Ready || len(st.VMs) != 2 {
		t.Fatalf("state %+v", st)
	}
	a := find(st, "a")
	if a.State != VMRunning || a.MachineType != "e2-small" || find(st, "b").State != VMStopped {
		t.Errorf("VMs %+v", st.VMs)
	}
	if want := []Port{{Local: "8787", Remote: "8787"}, {Local: "8888", Remote: "80"}}; !reflect.DeepEqual(a.Ports, want) {
		t.Errorf("ports %+v", a.Ports)
	}
}

func TestStartVM(t *testing.T) {
	e := setup(t)
	op, st := e.ended(e.StartVM("b"))
	if op.Status != OpDone || op.VM != "b" {
		t.Errorf("op %+v", op)
	}
	// The VM is up to date by the time the operation has ended.
	b := find(st, "b")
	if b.State != VMRunning || !b.Ports[0].Up || b.Ports[0].URL != "http://localhost:8787" {
		t.Errorf("b = %+v", b)
	}
	want := []string{"Starting instance...", "Instance started.", "Waiting for SSH to become available...",
		"SSH is ready.", "Starting SSH tunnels...", "Tunnel 8787:8787 started", "Tunnel 8888:80 started"}
	var got []string
	for _, l := range e.Lines() {
		got = append(got, l.Text)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if !slices.Equal(got, want) || !slices.Equal(e.lines[op.ID], want) {
		t.Errorf("lines %q\nemitted %q", got, e.lines[op.ID])
	}
}

func TestTunnelFailure(t *testing.T) {
	e := setup(t)
	e.tun.fail = "8888"
	op, _ := e.ended(e.StartTunnels("a"))
	if op.Status != OpPartial || op.Message != "1 of 2 tunnels could not be opened" {
		t.Errorf("op %+v", op)
	}
}

func TestOneTunnel(t *testing.T) {
	e := setup(t)
	op, st := e.ended(e.StartTunnel("a", "8888"))
	if ports := find(st, "a").Ports; op.Status != OpDone || op.Title != "Open tunnel 8888 to a" || ports[0].Up || !ports[1].Up {
		t.Errorf("opened: op %+v, ports %+v", op, ports)
	}
	op, st = e.ended(e.StopTunnel("a", "8888"))
	if ports := find(st, "a").Ports; op.Status != OpDone || ports[1].Up {
		t.Errorf("closed: op %+v, ports %+v", op, ports)
	}
	e.tun.fail = "8787"
	if op, _ = e.ended(e.StartTunnel("a", "8787")); op.Status != OpFailed || op.Message != "port in use" {
		t.Errorf("failed: op %+v", op)
	}
}

func TestStopVMAsks(t *testing.T) {
	e := setup(t)
	id, err := e.StopVM("a")
	if err != nil {
		t.Fatal(err)
	}
	q := e.question()
	if q.Title != "Stop a?" {
		t.Errorf("question %+v", q)
	}
	e.Answer(q.ID, false)
	op, st := e.ended(id, nil)
	if op.Status != OpCancelled || find(st, "a").State != VMRunning || st.Question != nil {
		t.Errorf("after no: op %+v, state %+v", op, st)
	}

	id, _ = e.StopVM("a")
	e.Answer(e.question().ID, true)
	op, st = e.ended(id, nil)
	if op.Status != OpDone || find(st, "a").State != VMStopped {
		t.Errorf("after yes: op %+v, state %+v", op, st)
	}
	if n := e.shown.Load(); n != 2 {
		t.Errorf("window shown %d times for 2 questions", n)
	}
}

func TestStopAll(t *testing.T) {
	e := setup(t)
	e.g.stopErr = errors.New("boom")
	id, _ := e.StopAll()
	q := e.question()
	if q.Confirm != "Stop All" {
		t.Errorf("question %+v", q)
	}
	e.Answer(q.ID, true)
	op, _ := e.ended(id, nil)
	if op.Status != OpPartial || op.Message != "1 VM may still be running" {
		t.Errorf("op %+v", op)
	}
}

func TestConflictAndCancel(t *testing.T) {
	e := setup(t)
	e.g.ssh = func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
	id, err := e.StartTunnels("a")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.StopTunnels("a"); err == nil || !strings.Contains(err.Error(), "Open tunnels to a") {
		t.Errorf("same VM: %v", err)
	}
	if _, err := e.StopAll(); err == nil {
		t.Error("stop all was not refused")
	}
	if _, err := e.StopTunnels("b"); err != nil {
		t.Errorf("other VM: %v", err)
	}
	e.Cancel(id)
	if op, _ := e.ended(id, nil); op.Status != OpCancelled || op.Cancelling {
		t.Errorf("op %+v", op)
	}
}

func TestExpiredLogin(t *testing.T) {
	e := setup(t)
	e.g.mu.Lock()
	e.g.noAuth, e.g.readErr = true, errors.New("reauthentication failed")
	e.g.mu.Unlock()
	e.Refresh()
	st := e.wait("preflight to notice", func(st State) bool { return !st.Preflight.Ready && find(st, "a").StatusError != "" })
	if st.Preflight.LoggedIn || find(st, "a").State != VMUnknown {
		t.Errorf("state %+v", st)
	}
}

func TestLogin(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs sh")
	}
	e := setup(t)
	e.g.mu.Lock()
	e.g.noAuth = true
	e.g.mu.Unlock()
	marker := filepath.Join(t.TempDir(), "child-survived")
	script := "echo visit https://example.com"
	e.loginCommand = func(core.AuthKind) *exec.Cmd { return exec.Command("sh", "-c", script) }

	e.g.mu.Lock()
	e.g.noAuth = false // as if the command had logged in
	e.g.mu.Unlock()
	op, st := e.ended(e.Login(core.AuthLogin))
	if op.Status != OpDone || op.Login != core.AuthLogin || !st.Preflight.LoggedIn {
		t.Errorf("op %+v, preflight %+v", op, st.Preflight)
	}
	if l := e.Lines(); len(l) != 2 || l[1].Text != "visit https://example.com" {
		t.Errorf("lines %+v", l)
	}

	// Cancelling ends the processes gcloud started as well.
	script = "(sleep 1; touch '" + marker + "') & wait"
	id, err := e.Login(core.AuthADC)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Login(core.AuthLogin); err == nil {
		t.Error("a second login was not refused")
	}
	time.Sleep(200 * time.Millisecond)
	e.Cancel(id)
	if op, _ := e.ended(id, nil); op.Status != OpCancelled {
		t.Errorf("op %+v", op)
	}
	time.Sleep(1200 * time.Millisecond)
	if _, err := os.Stat(marker); err == nil {
		t.Error("a child process outlived the cancelled login")
	}

	if _, err := e.Login("root"); err == nil {
		t.Error("an unknown login was accepted")
	}
}

func TestSeesOtherProcessesTunnels(t *testing.T) {
	e := setup(t)
	e.tun.set("a", "8787:8787")
	e.tun.set("a", "2222:22") // for copying files, not for a browser
	e.refreshTunnels()
	st := e.wait("tunnels", func(st State) bool { return find(st, "a").tunnelsUp() == 2 })
	want := []Port{
		{Local: "8787", Remote: "8787", Up: true, URL: "http://localhost:8787"},
		{Local: "8888", Remote: "80"},
		{Local: "2222", Remote: "22", Up: true},
	}
	if got := find(st, "a").Ports; !reflect.DeepEqual(got, want) {
		t.Errorf("ports %+v", got)
	}
	if err := e.OpenTunnel("a", "8787"); err != nil || <-e.opened != "http://localhost:8787" {
		t.Errorf("open: %v", err)
	}
	for _, port := range []string{"8888", "2222"} {
		if err := e.OpenTunnel("a", port); err == nil {
			t.Errorf("opened port %s", port)
		}
	}
}

func TestQuit(t *testing.T) {
	e := setup(t)
	if !e.ConfirmQuit() {
		t.Fatal("asked although nothing is running")
	}
	e.g.ssh = func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
	if _, err := e.StartTunnels("a"); err != nil {
		t.Fatal(err)
	}
	if e.ConfirmQuit() || e.ConfirmQuit() {
		t.Fatal("did not ask")
	}
	q := e.question()
	e.Answer(q.ID, false)
	e.wait("no question", func(st State) bool { return st.Question == nil })
	if e.ConfirmQuit() {
		t.Fatal("did not ask again")
	}
	e.Answer(e.question().ID, true)
	<-e.quit
	if !e.ConfirmQuit() {
		t.Error("asked again after yes")
	}
}

func TestRedrawnLines(t *testing.T) {
	a := New(&core.Core{}, "", Hooks{})
	o := &operation{Op: Op{ID: 1}}
	a.ops = append(a.ops, o)
	for _, e := range []core.Event{
		core.Output{Line: "10%", Replace: true}, core.Output{Line: "50%", Replace: true}, core.Output{Line: "100%"},
		core.Warning{Text: "careful"},
	} {
		a.logEvent(o, e)
	}
	want := []Line{{1, 0, "100%", LevelOutput}, {1, 1, "Warning: careful", LevelWarning}}
	if got := a.Lines(); !reflect.DeepEqual(got, want) {
		t.Errorf("lines %+v", got)
	}
}

func TestTrayMenu(t *testing.T) {
	e := setup(t)
	e.tun.set("a", "8787:8787")
	e.refreshTunnels()
	st := e.wait("tunnel", func(st State) bool { return find(st, "a").tunnelsUp() == 1 })
	menu := e.TrayMenu(st)
	if menu[0].Label != "1 VM running, 1 tunnel open" || menu[2].Label != "a" || menu[4].Label != "Stop All VMs…" {
		t.Fatalf("menu %+v", menu)
	}
	var rows []string
	for _, it := range menu[2].Items {
		rows = append(rows, it.Label)
	}
	if want := []string{"Running, e2-small", "Open localhost:8787", "", "Close Tunnels", "Stop VM…"}; !slices.Equal(rows, want) {
		t.Errorf("rows %q", rows)
	}
	if !SameTray(menu, e.TrayMenu(st)) {
		t.Error("the same menu looks different")
	}

	// Stopping brings up the window's question, and no leaves the VM alone.
	stop := menu[2].Items[4].Click
	stop()
	q := e.question()
	if q.Title != "Stop a?" || q.Confirm != "Stop VM" {
		t.Errorf("question %+v", q)
	}
	e.Answer(q.ID, false)
	st = e.wait("the stop to be declined", func(st State) bool { return st.Question == nil && st.Ops[0].Ended != 0 })
	if vm := find(st, "a"); st.Ops[0].Status != OpCancelled || vm.State != VMRunning || vm.tunnelsUp() != 1 {
		t.Errorf("after no: op %+v, VM %+v", st.Ops[0], vm)
	}
	if n := e.shown.Load(); n != 1 {
		t.Errorf("window shown %d times for the question", n)
	}
	stop()
	e.Answer(e.question().ID, true)
	st = e.wait("a to stop", func(st State) bool { return find(st, "a").State == VMStopped && st.Ops[0].Ended != 0 })
	after := e.TrayMenu(st)
	if len(after) != 1 || after[0].Label != "0 VMs running, 0 tunnels open" || SameTray(menu, after) {
		t.Errorf("menu %+v", after)
	}
}
