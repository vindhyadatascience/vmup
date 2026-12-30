package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/vindhyadatascience/vmup/internal/config"
	"github.com/vindhyadatascience/vmup/internal/core"
	"github.com/vindhyadatascience/vmup/internal/gcloud"
)

const password = "s3cret"

type fakeGCloud struct {
	core.GCloud     // panics on anything not faked
	missing, noAuth bool
	status          string
	diskUsers       []string
	sshErr          error
	copyErr         error

	mu    sync.Mutex
	calls []string
}

func (g *fakeGCloud) call(s string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls = append(g.calls, s)
}

func (g *fakeGCloud) Installed() bool                                      { return !g.missing }
func (g *fakeGCloud) HasAuth(context.Context) bool                         { return !g.noAuth }
func (g *fakeGCloud) HasADC(context.Context) bool                          { return true }
func (g *fakeGCloud) InstanceStatus(context.Context, config.Config) string { return g.status }
func (g *fakeGCloud) StartInstance(context.Context, config.Config) error   { g.call("start"); return nil }
func (g *fakeGCloud) StopInstance(context.Context, config.Config) error    { g.call("stop"); return nil }
func (g *fakeGCloud) WaitForSSH(context.Context, config.Config, time.Duration, func(int, time.Duration)) error {
	return g.sshErr
}
func (g *fakeGCloud) Instances(context.Context, string) (map[string]gcloud.InstanceInfo, error) {
	return map[string]gcloud.InstanceInfo{"box": {Status: g.status}}, nil
}
func (g *fakeGCloud) Disks(context.Context, string) (map[string]gcloud.DiskInfo, error) {
	return map[string]gcloud.DiskInfo{"data": {Status: "READY", SizeGB: "50", DiskType: "pd-ssd", Users: g.diskUsers}}, nil
}
func (g *fakeGCloud) Disk(context.Context, config.DiskConfig) (gcloud.DiskInfo, error) {
	return gcloud.DiskInfo{Status: "READY", SizeGB: "50", DiskType: "pd-ssd", Users: g.diskUsers}, nil
}
func (g *fakeGCloud) BootDisk(context.Context, config.Config) (string, int, error) {
	return "boot", 20, nil
}
func (g *fakeGCloud) GrowDisk(_ context.Context, _ config.Config, disk string, sizeGB int) error {
	g.call(fmt.Sprintf("grow %s %d", disk, sizeGB))
	return nil
}
func (g *fakeGCloud) GrowRootFilesystem(context.Context, config.Config) error { return nil }
func (g *fakeGCloud) Copy(_ context.Context, _ config.Config, _ core.TransferSpec, out io.Writer) error {
	g.call("copy")
	_, _ = io.WriteString(out, "No such file\n")
	return g.copyErr
}
func (g *fakeGCloud) HourlyRate(context.Context, config.Config) float64 { return 0.25 }
func (g *fakeGCloud) Project(context.Context) string                    { return "proj" }
func (g *fakeGCloud) Account(context.Context) (string, string)          { return "ann", "example.com" }
func (g *fakeGCloud) Rates(context.Context, string) core.Rates {
	return core.Rates{"e2": {VCPURate: 1, MemoryRate: 1}}
}
func (g *fakeGCloud) MachineTypes(context.Context, string, string) ([]core.MachineType, error) {
	return []core.MachineType{{Name: "e2-small", GuestCpus: 2, MemoryMB: 2048}, {Name: "t2a-standard-1", Architecture: "ARM64"}}, nil
}
func (g *fakeGCloud) StandardImages(context.Context) ([]core.Image, error) {
	return []core.Image{{Name: "debian-12", Family: "debian", Project: "debian-cloud"}, {Name: "rocky-9", Project: "rocky"}}, nil
}
func (g *fakeGCloud) Images(context.Context, string) ([]core.Image, error) { return nil, nil }

type fakeTerraform struct {
	mu    sync.Mutex
	calls []string
	fail  error
	block func(context.Context) // called by apply
}

func (t *fakeTerraform) InstalledPath() string                           { return "/tf" }
func (t *fakeTerraform) EnsureInstalled(context.Context) (string, error) { return "/tf", nil }
func (t *fakeTerraform) Open(dir, _ string, out io.Writer) (core.Workspace, error) {
	return workspace{t, dir, out}, nil
}
func (t *fakeTerraform) ran() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Clone(t.calls)
}

type workspace struct {
	t   *fakeTerraform
	dir string
	out io.Writer
}

func (w workspace) run(step string) error {
	w.t.mu.Lock()
	defer w.t.mu.Unlock()
	w.t.calls = append(w.t.calls, step)
	// The real one quotes the startup script, password and all.
	name := filepath.Base(w.dir)
	if cfg, err := core.LoadVM(name); err == nil {
		_, _ = io.WriteString(w.out, "startup-script: Password="+cfg.Password+"\n")
	}
	return w.t.fail
}
func (w workspace) Init(context.Context) error { return w.run("init") }
func (w workspace) Apply(ctx context.Context) error {
	if w.t.block != nil {
		w.t.block(ctx)
	}
	return w.run("apply")
}
func (w workspace) Destroy(context.Context) error                { return w.run("destroy") }
func (w workspace) Import(context.Context, string, string) error { return w.run("import") }

type fakeTunnels struct {
	core.TunnelManager
	mu sync.Mutex
	up map[string]int
}

func (t *fakeTunnels) Refresh() {}
func (t *fakeTunnels) StartTunnel(_ config.Config, pp config.PortPair) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.up[pp.Local+":"+pp.Remote] = 42
	return nil
}
func (t *fakeTunnels) StopAll(string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.up = map[string]int{}
}
func (t *fakeTunnels) ActivePIDsForVM(vm string) map[string]int {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := map[string]int{}
	if vm == "box" {
		for k, v := range t.up {
			out[k] = v
		}
	}
	return out
}

type env struct {
	t    *testing.T
	g    *fakeGCloud
	tf   *fakeTerraform
	tun  *fakeTunnels
	cs   *mcp.ClientSession
	done chan error // gets Run's result

	mu       sync.Mutex
	progress []string
	logs     []string
}

// setup connects a client to a server over fakes that manages a running VM "box"
// and a disk "data".
func setup(t *testing.T) *env {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	noErr(t, config.WriteTFVars(filepath.Join(config.ProjectDir("box"), "terraform.tfvars"), config.Config{
		Username: "ann", UserDomain: "example.com", Password: password, Timestamp: "ts",
		ProjectID: "proj", VMName: "box", Image: "debian-12", ImageProject: "debian-cloud",
		Region: "us-central1", Zone: "us-central1-a", MachineType: "e2-small", BootDiskSize: "20", PortMapping: "8787:8787",
	}))
	noErr(t, config.WriteDiskTFVars(filepath.Join(config.DiskDir("data"), "terraform.tfvars"), config.DiskConfig{
		Name: "data", ProjectID: "proj", Zone: "us-central1-a", DiskType: "pd-ssd", SizeGB: "50"}))

	e := &env{t: t, g: &fakeGCloud{status: "RUNNING"}, tf: &fakeTerraform{},
		tun: &fakeTunnels{up: map[string]int{"8787:8787": 42}}, done: make(chan error, 1)}
	serverT, clientT := mcp.NewInMemoryTransports()
	srv := New(&core.Core{GCloud: e.g, Terraform: e.tf, Tunnels: e.tun, FrontEnd: "mcp"}, "test")
	go func() { e.done <- srv.Run(context.Background(), serverT) }()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "0"}, &mcp.ClientOptions{
		ProgressNotificationHandler: func(_ context.Context, r *mcp.ProgressNotificationClientRequest) {
			e.mu.Lock()
			defer e.mu.Unlock()
			e.progress = append(e.progress, r.Params.Message)
		},
		LoggingMessageHandler: func(_ context.Context, r *mcp.LoggingMessageRequest) {
			e.mu.Lock()
			defer e.mu.Unlock()
			e.logs = append(e.logs, r.Params.Data.(string))
		},
		// The older protocol, which most clients speak, has a session-wide log level.
	}).Connect(context.Background(), clientT, &mcp.ClientSessionOptions{ProtocolVersion: "2025-06-18"})
	noErr(t, err)
	t.Cleanup(func() { _ = cs.Close() })
	e.cs = cs
	return e
}

func noErr(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func text(res *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

type object = map[string]any

// call calls a tool that is to succeed.
func (e *env) call(name string, args object) object {
	e.t.Helper()
	params := &mcp.CallToolParams{Name: name, Arguments: args}
	params.SetProgressToken("tok")
	res, err := e.cs.CallTool(context.Background(), params)
	noErr(e.t, err)
	if res.IsError {
		e.t.Fatalf("%s: %s", name, text(res))
	}
	var out object
	noErr(e.t, json.Unmarshal([]byte(text(res)), &out))
	return out
}

// fails calls a tool that is to fail, and returns the error.
func (e *env) fails(name string, args object, want string) string {
	e.t.Helper()
	res, err := e.cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	noErr(e.t, err)
	if !res.IsError || !strings.Contains(text(res), want) {
		e.t.Fatalf("%s: got %q (error: %v), want an error with %q", name, text(res), res.IsError, want)
	}
	return text(res)
}

// refuses calls a tool that is to return a dry run and change nothing.
func (e *env) refuses(name string, args object) object {
	e.t.Helper()
	out := e.call(name, args)
	if out["dry_run"] != true {
		e.t.Fatalf("%s: not a dry run: %v", name, out)
	}
	if ran := e.tf.ran(); len(ran) > 0 || len(e.g.calls) > 0 {
		e.t.Fatalf("%s changed something: %v %v", name, ran, e.g.calls)
	}
	return out
}

func (e *env) wantRan(want ...string) {
	e.t.Helper()
	if got := e.tf.ran(); !slices.Equal(got, want) {
		e.t.Errorf("terraform ran %q, want %q", got, want)
	}
}

func TestTools(t *testing.T) {
	e := setup(t)
	res, err := e.cs.ListTools(context.Background(), nil)
	noErr(t, err)

	want := map[string]kind{
		"status": reads, "doctor": reads,
		"vm_list": reads, "vm_status": reads, "vm_plan": reads, "vm_create": changes, "vm_update": destroys,
		"vm_start": changes, "vm_stop": destroys, "vm_stop_all": destroys, "vm_destroy": destroys,
		"tunnel_list": reads, "tunnel_start": changes, "tunnel_stop": changes,
		"transfer": destroys, "transfer_tunnel": changes,
		"disk_list": reads, "disk_create": changes, "disk_import": changes, "disk_resize": changes,
		"disk_attach": destroys, "disk_detach": changes, "disk_delete": destroys,
		"zone_list": reads, "machine_type_list": reads, "image_list": reads,
	}
	for _, tl := range res.Tools {
		k, ok := want[tl.Name]
		delete(want, tl.Name)
		if a := tl.Annotations; !ok || a.ReadOnlyHint != (k == reads) || a.DestructiveHint == nil || *a.DestructiveHint != (k == destroys) {
			t.Errorf("%s: unexpected tool or annotations %+v", tl.Name, a)
		}
	}
	if len(want) > 0 {
		t.Errorf("missing tools: %v", want)
	}
}

func TestStatus(t *testing.T) {
	e := setup(t)
	out := e.call("status", nil)
	vm := out["vms"].([]any)[0].(object)
	if out["vms_running"] != 1.0 || vm["status"] != "RUNNING" ||
		vm["tunnels"].([]any)[0].(object)["url"] != "http://localhost:8787" ||
		out["disks"].([]any)[0].(object)["name"] != "data" || out["ready"].(object)["ok"] != true {
		t.Errorf("status = %v", out)
	}
	for _, name := range []string{"status", "vm_list"} {
		b, _ := json.Marshal(e.call(name, nil))
		if strings.Contains(string(b), password) {
			t.Errorf("%s shows the password", name)
		}
	}
	if out := e.call("vm_status", object{"name": "box"}); out["password"] != nil {
		t.Errorf("vm_status shows the password unasked: %v", out)
	}
	if out := e.call("vm_status", object{"name": "box", "show_password": true}); out["password"] != password {
		t.Errorf("vm_status = %v", out)
	}
}

func TestDestroy(t *testing.T) {
	e := setup(t)
	out := e.refuses("vm_destroy", object{"name": "box"})
	if out["action"] != "destroy" || out["plan"].(object)["destroys"].(object)["name"] != "box" {
		t.Errorf("dry run = %v", out)
	}
	if _, err := core.LoadVM("box"); err != nil || len(e.tun.up) != 1 {
		t.Fatalf("the dry run changed the VM: %v, tunnels %v", err, e.tun.up)
	}

	noErr(t, e.cs.SetLoggingLevel(context.Background(), &mcp.SetLoggingLevelParams{Level: "debug"}))
	e.call("vm_destroy", object{"name": "box", "confirm": true})
	e.wantRan("init", "destroy")
	e.fails("vm_destroy", object{"name": "box", "confirm": true}, `no VM named "box"`)

	// Notifications arrive before the result, but are handled on their own.
	_ = e.cs.Ping(context.Background(), nil)
	e.mu.Lock()
	defer e.mu.Unlock()
	for what, got := range map[string][]string{"progress": e.progress, "logs": e.logs} {
		all := strings.Join(got, "\n")
		if !strings.Contains(all, "Running terraform destroy...") || !strings.Contains(all, "Password=(hidden)") {
			t.Errorf("%s = %q", what, all)
		}
		if strings.Contains(all, password) {
			t.Errorf("%s shows the password", what)
		}
	}
}

func TestCreate(t *testing.T) {
	e := setup(t)
	args := object{"name": "new", "image": "debian-12", "image_project": "debian-cloud", "zone": "europe-west1-b"}
	if out := e.call("vm_plan", args); out["action"] != "create" || out["estimated_hourly_usd"] != 0.25 {
		t.Errorf("plan = %v", out)
	}
	e.refuses("vm_create", args)
	if _, err := core.LoadVM("new"); err == nil {
		t.Fatal("the dry run saved the VM")
	}
	e.fails("vm_create", object{"name": "new"}, "invalid image")
	e.fails("vm_create", object{"name": "box", "confirm": true}, "use vm_update")

	args["confirm"] = true
	out := e.call("vm_create", args)
	if out["created"] != true || out["tunnels"].([]any)[0].(object)["url"] != "http://localhost:8787" {
		t.Errorf("result = %v", out)
	}
	e.wantRan("init", "apply")
	cfg, err := core.LoadVM("new")
	noErr(t, err)
	if cfg.Region != "europe-west1" || cfg.ProjectID != "proj" || cfg.Username != "ann" || cfg.Password == "" {
		t.Errorf("config = %+v", cfg)
	}
}

func TestCreateFails(t *testing.T) {
	e := setup(t)
	e.tf.fail = errors.New("quota exceeded")
	got := e.fails("vm_create", object{"name": "new", "image": "i", "image_project": "p", "confirm": true}, "terraform init: quota exceeded")
	cfg, err := core.LoadVM("new")
	noErr(t, err)
	if !strings.Contains(got, "vm_update to try again") || !strings.Contains(got, "Password=(hidden)") || strings.Contains(got, cfg.Password) {
		t.Errorf("error = %q", got)
	}
}

func TestUpdate(t *testing.T) {
	e := setup(t)
	// A change that may cost the boot disk takes more than confirm.
	args := object{"name": "box", "zone": "us-east1-b", "confirm": true}
	if out := e.refuses("vm_update", args); out["plan"].(object)["may_recreate_vm"] != true {
		t.Errorf("dry run = %v", out)
	}
	e.refuses("vm_update", object{"name": "box", "machine_type": "e2-medium"})
	// Shrinking the boot disk is such a change, growing it is not.
	disk := object{"name": "box", "boot_disk_gb": 10, "confirm": true}
	if out := e.refuses("vm_update", disk); out["plan"].(object)["may_recreate_vm"] != true {
		t.Errorf("dry run = %v", out)
	}
	disk = object{"name": "box", "boot_disk_gb": 50}
	if out := e.refuses("vm_update", disk); out["plan"].(object)["may_recreate_vm"] != nil {
		t.Errorf("dry run = %v", out)
	}
	e.call("vm_update", object{"name": "box", "machine_type": "e2-medium", "port_mapping": "none", "confirm": true})
	e.wantRan("init", "apply")
	cfg, _ := core.LoadVM("box")
	if cfg.MachineType != "e2-medium" || cfg.PortMapping != "" || cfg.Zone != "us-central1-a" || cfg.Password != password {
		t.Errorf("config = %+v", cfg)
	}
	disk["confirm"] = true
	e.call("vm_update", disk)
	if !slices.Contains(e.g.calls, "grow boot 50") {
		t.Errorf("calls = %q", e.g.calls)
	}
	args["allow_recreate"] = true
	e.call("vm_update", args)
	if cfg, _ := core.LoadVM("box"); cfg.Region != "us-east1" {
		t.Errorf("config = %+v", cfg)
	}
}

// A client that gives up on a call, or goes away, must not stop terraform.
func TestTerraformOutlivesClient(t *testing.T) {
	e := setup(t)
	started, finish := make(chan struct{}), make(chan struct{})
	var cancelled error
	e.tf.block = func(ctx context.Context) {
		close(started)
		<-finish
		cancelled = ctx.Err()
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		_, _ = e.cs.CallTool(ctx, &mcp.CallToolParams{Name: "vm_update", Arguments: object{"name": "box", "confirm": true}})
	}()
	<-started
	cancel()
	go func() { _ = e.cs.Close() }()
	select {
	case <-e.done:
		t.Fatal("the server ended with terraform still running")
	case <-time.After(200 * time.Millisecond):
	}
	close(finish)
	<-e.done
	noErr(t, cancelled)
	e.wantRan("init", "apply")
}

func TestStartStop(t *testing.T) {
	e := setup(t)
	e.g.status = "TERMINATED"
	e.fails("tunnel_start", object{"name": "box"}, "VM box is not running")
	out := e.call("vm_start", object{"name": "box"})
	if out["already_running"] != false || out["tunnels"].([]any)[0].(object)["local_port"] != "8787" {
		t.Errorf("result = %v", out)
	}
	e.g.sshErr = errors.New("timed out")
	e.fails("vm_start", object{"name": "box"}, "VM box is running, and billed")

	e.call("vm_stop", object{"name": "box"})
	if out := e.call("tunnel_list", nil); len(out["tunnels"].([]any)) != 0 {
		t.Errorf("tunnels = %v", out)
	}
	e.g.status, e.g.calls = "RUNNING", nil
	if out := e.refuses("vm_stop_all", nil); out["plan"].(object)["vms"].(object)["box"] != "RUNNING" {
		t.Errorf("dry run = %v", out)
	}
	e.call("vm_stop_all", object{"confirm": true})
	if !slices.Equal(e.g.calls, []string{"stop"}) {
		t.Errorf("calls = %q", e.g.calls)
	}
}

func TestDisks(t *testing.T) {
	e := setup(t)
	if out := e.refuses("disk_create", object{"name": "more", "zone": "us-central1-a", "size_gb": 100}); out["plan"].(object)["estimated_monthly_usd"] != 10.0 {
		t.Errorf("dry run = %v", out)
	}
	if out := e.refuses("disk_resize", object{"name": "data", "size_gb": 80}); out["plan"].(object)["from_gb"] != 50.0 {
		t.Errorf("dry run = %v", out)
	}
	e.fails("disk_resize", object{"name": "data", "size_gb": 20, "confirm": true}, "disks can only grow")
	e.refuses("disk_attach", object{"name": "data", "vm": "box", "mount": true, "format": true})
	e.refuses("disk_delete", object{"name": "data"})
	e.g.diskUsers = []string{"box"}
	e.fails("disk_delete", object{"name": "data", "confirm": true}, "detach it first")
	e.g.diskUsers = nil
	e.wantRan()

	e.call("disk_create", object{"name": "more", "zone": "us-central1-a", "size_gb": 100, "confirm": true})
	e.call("disk_delete", object{"name": "data", "confirm": true})
	e.wantRan("init", "apply", "init", "apply", "destroy")
}

func TestTransfer(t *testing.T) {
	e := setup(t)
	e.fails("transfer", object{"vm": "box", "direction": "down", "local": "x", "remote": "~/x"}, "absolute path")
	e.fails("transfer", object{"vm": "box", "direction": "left", "local": "/x", "remote": "~/x"}, "use up or down")
	args := object{"vm": "box", "direction": "down", "local": "~/x", "remote": "~/x"}
	e.call("transfer", args)
	e.g.copyErr = errors.New("exit status 1")
	e.fails("transfer", args, "copy failed: exit status 1\n\nLast output:\nNo such file")
}

func TestPrerequisites(t *testing.T) {
	e := setup(t)
	e.g.noAuth = true
	if out := e.call("doctor", nil); out["ok"] != false || out["user_should_run"] != "gcloud auth login" {
		t.Errorf("doctor = %v", out)
	}
	e.fails("disk_resize", object{"name": "data", "size_gb": 80}, "run 'gcloud auth login'")
	e.g.missing = true
	if out := e.call("doctor", nil); out["gcloud_installed"] != false {
		t.Errorf("doctor = %v", out)
	}
	e.fails("vm_list", nil, "gcloud CLI is required")
}

func TestCatalog(t *testing.T) {
	e := setup(t)
	out := e.call("machine_type_list", object{"zone": "us-central1-a", "filter": "e2"})
	if ms := out["machine_types"].([]any); len(ms) != 1 || ms[0].(object)["estimated_hourly_usd"] != 4.0 {
		t.Errorf("machine types = %v", out)
	}
	out = e.call("image_list", object{"filter": "debian"})
	if is := out["images"].([]any); len(is) != 1 || is[0].(object)["image_project"] != "debian-cloud" {
		t.Errorf("images = %v", out)
	}
}
