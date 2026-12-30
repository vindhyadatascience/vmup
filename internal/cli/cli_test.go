package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vindhyadatascience/vmup/internal/config"
	"github.com/vindhyadatascience/vmup/internal/core"
	"github.com/vindhyadatascience/vmup/internal/gcloud"
	"github.com/vindhyadatascience/vmup/internal/terminal"
)

// fakeGCloud panics on anything not faked.
type fakeGCloud struct {
	core.GCloud
	missing, noAuth bool
	status          map[string]string
	disks           map[string]gcloud.DiskInfo
	own, standard   []core.Image
	copied          core.TransferSpec
	failFormat      bool
	unlisted        string // a VM that is there but not in Instances
	calls           []string
}

func (g *fakeGCloud) Installed() bool                                      { return !g.missing }
func (g *fakeGCloud) HasAuth(context.Context) bool                         { return !g.noAuth }
func (g *fakeGCloud) HasADC(context.Context) bool                          { return true }
func (g *fakeGCloud) Project(context.Context) string                       { return "proj" }
func (g *fakeGCloud) Account(context.Context) (string, string)             { return "ann", "example.com" }
func (g *fakeGCloud) HourlyRate(context.Context, config.Config) float64    { return 0.25 }
func (g *fakeGCloud) StandardImages(context.Context) ([]core.Image, error) { return g.standard, nil }
func (g *fakeGCloud) Images(context.Context, string) ([]core.Image, error) {
	if g.own == nil {
		return nil, errors.New("API error 403")
	}
	return g.own, nil
}
func (g *fakeGCloud) InstanceStatus(_ context.Context, cfg config.Config) string {
	if s := g.status[cfg.VMName]; s != "" {
		return s
	}
	return "UNKNOWN"
}
func (g *fakeGCloud) StartInstance(_ context.Context, cfg config.Config) error {
	g.status[cfg.VMName] = "RUNNING"
	return nil
}
func (g *fakeGCloud) StopInstance(_ context.Context, cfg config.Config) error {
	if cfg.VMName == "stuck" {
		return errors.New("cannot stop")
	}
	g.status[cfg.VMName] = "TERMINATED"
	return nil
}
func (g *fakeGCloud) WaitForSSH(context.Context, config.Config, time.Duration, func(int, time.Duration)) error {
	return nil
}
func (g *fakeGCloud) Instances(context.Context, string) (map[string]gcloud.InstanceInfo, error) {
	out := map[string]gcloud.InstanceInfo{}
	for name, s := range g.status {
		if name != g.unlisted {
			out[name] = gcloud.InstanceInfo{Status: s}
		}
	}
	return out, nil
}
func (g *fakeGCloud) Disks(context.Context, string) (map[string]gcloud.DiskInfo, error) {
	return g.disks, nil
}
func (g *fakeGCloud) Disk(_ context.Context, cfg config.DiskConfig) (gcloud.DiskInfo, error) {
	if d, ok := g.disks[cfg.Name]; ok {
		return d, nil
	}
	return gcloud.DiskInfo{}, gcloud.ErrDiskNotFound
}
func (g *fakeGCloud) BootDisk(_ context.Context, vm config.Config) (string, int, error) {
	if g.status[vm.VMName] == "" {
		return "", 0, gcloud.ErrInstanceNotFound
	}
	return "boot", 20, nil
}
func (g *fakeGCloud) AttachDisk(_ context.Context, vm config.Config, disk, mode string) error {
	g.calls = append(g.calls, "attach "+disk+" "+vm.VMName+" "+mode)
	return nil
}
func (g *fakeGCloud) DetachDisk(_ context.Context, vm config.Config, disk string) error {
	if vm.VMName == "stuck" {
		return errors.New("cannot detach")
	}
	return nil
}
func (g *fakeGCloud) FindDiskDevice(context.Context, config.Config, string, func(int)) (string, error) {
	return "/dev/sdb", nil
}
func (g *fakeGCloud) HasFilesystem(context.Context, config.Config, string) (bool, error) {
	return false, nil
}
func (g *fakeGCloud) FormatDisk(context.Context, config.Config, string, string) error {
	if g.failFormat {
		return errors.New("format failed")
	}
	return nil
}
func (g *fakeGCloud) MountDisk(context.Context, config.Config, string, string, string) error {
	return nil
}
func (g *fakeGCloud) UnmountDisk(context.Context, config.Config, string) error { return nil }
func (g *fakeGCloud) ConfigureFstab(context.Context, config.Config, string, string, string, string) error {
	return nil
}
func (g *fakeGCloud) SetMountOwnership(_ context.Context, _ config.Config, _, owner string) error {
	g.calls = append(g.calls, "own "+owner)
	return nil
}
func (g *fakeGCloud) Copy(_ context.Context, _ config.Config, spec core.TransferSpec, _ io.Writer) error {
	g.copied = spec
	return nil
}

// fakeTerraform is its own Workspace.
type fakeTerraform struct {
	err     error
	onApply func(context.Context)
}

func (t *fakeTerraform) InstalledPath() string { return "" }
func (t *fakeTerraform) EnsureInstalled(context.Context) (string, error) {
	return "/bin/terraform", nil
}
func (t *fakeTerraform) Open(string, string, io.Writer) (core.Workspace, error) {
	return t, nil
}
func (t *fakeTerraform) Init(context.Context) error { return nil }
func (t *fakeTerraform) Apply(ctx context.Context) error {
	if t.onApply != nil {
		t.onApply(ctx)
	}
	return t.err
}
func (t *fakeTerraform) Destroy(context.Context) error                { return t.err }
func (t *fakeTerraform) Import(context.Context, string, string) error { return t.err }

type fakeTunnels struct {
	core.TunnelManager
	up map[string]map[string]int
}

func (t *fakeTunnels) Refresh() {}
func (t *fakeTunnels) StartTunnel(cfg config.Config, pp config.PortPair) error {
	if pp.Local == "666" {
		return errors.New("port in use")
	}
	if t.up[cfg.VMName] == nil {
		t.up[cfg.VMName] = map[string]int{}
	}
	t.up[cfg.VMName][pp.Local+":"+pp.Remote] = 42
	return nil
}
func (t *fakeTunnels) StopAll(vm string)                        { delete(t.up, vm) }
func (t *fakeTunnels) ActivePIDsForVM(vm string) map[string]int { return t.up[vm] }

type env struct {
	t           *testing.T
	g           *fakeGCloud
	tf          *fakeTerraform
	tun         *fakeTunnels
	interactive bool
	in          io.Reader
	session     error  // how one ends
	opened      string // the terminal that was last opened
	out, err    string // of the last run
}

func setup(t *testing.T) *env {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	// Saving also drops the settings cached from an earlier test's home.
	if err := config.SaveSettings(config.Settings{}); err != nil {
		t.Fatal(err)
	}
	return &env{t: t, g: &fakeGCloud{status: map[string]string{}, disks: map[string]gcloud.DiskInfo{}},
		tf: &fakeTerraform{}, tun: &fakeTunnels{up: map[string]map[string]int{}}, in: strings.NewReader("")}
}

func (e *env) runCtx(ctx context.Context, args ...string) int {
	var out, errOut bytes.Buffer
	a := &app{in: e.in, out: &out, err: &errOut, interactive: e.interactive,
		runSession: func(cmd *exec.Cmd) error {
			fmt.Fprintln(cmd.Stdout, strings.Join(cmd.Args[:4], " "))
			return e.session
		},
		openTerminal: func(_ context.Context, id string, _ *exec.Cmd) (terminal.Terminal, error) {
			e.opened = id
			return terminal.Terminal{ID: "kitty", Name: "Kitty"}, nil
		},
		newCore: func() *core.Core {
			return &core.Core{GCloud: e.g, Terraform: e.tf, Tunnels: e.tun, FrontEnd: "cli"}
		}}
	code := a.run(ctx, args)
	e.out, e.err = out.String(), errOut.String()
	return code
}

// want runs a command line and checks its exit code.
func (e *env) want(code int, args ...string) {
	e.t.Helper()
	if got := e.runCtx(context.Background(), args...); got != code {
		e.t.Fatalf("vmup %s: exit code %d, want %d\nstdout: %s\nstderr: %s", strings.Join(args, " "), got, code, e.out, e.err)
	}
}

// wantJSON is want with --json, and checks all of stdout.
func (e *env) wantJSON(code int, want string, args ...string) {
	e.t.Helper()
	e.want(code, append(args, "--json")...)
	var g, w any
	if err := json.Unmarshal([]byte(e.out), &g); err != nil {
		e.t.Fatalf("vmup %v: %v in %q", args, err, e.out)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		e.t.Fatalf("bad test: %v in %s", err, want)
	}
	if !reflect.DeepEqual(g, w) {
		e.t.Errorf("vmup %v:\n got %s\nwant %s", args, e.out, want)
	}
}

// wantError is wantJSON for a failure without a result.
func (e *env) wantError(code int, kind string, args ...string) {
	e.t.Helper()
	e.want(code, append(args, "--json")...)
	var got struct {
		Error  errorJSON
		Result any
	}
	if err := json.Unmarshal([]byte(e.out), &got); err != nil {
		e.t.Fatalf("vmup %v: %v in %q", args, err, e.out)
	}
	if got.Error.Kind != kind || got.Error.Message == "" || got.Result != nil {
		e.t.Errorf("vmup %v: got %s, want kind %s", args, e.out, kind)
	}
}

func (e *env) contains(what, got, want string) {
	e.t.Helper()
	if !strings.Contains(got, want) {
		e.t.Errorf("%s: %q does not contain %q", what, got, want)
	}
}

func (e *env) addVM(name, status string) {
	e.t.Helper()
	e.g.status[name] = status
	err := config.WriteTFVars(filepath.Join(config.ProjectDir(name), "terraform.tfvars"), config.Config{
		Username: "ann", UserDomain: "example.com", Password: "secret", Timestamp: "ts",
		ProjectID: "proj", VMName: name, Image: "debian-12-v1", ImageProject: "debian-cloud",
		Region: "us-central1", Zone: "us-central1-a", MachineType: "e2-small",
		BootDiskSize: "20", PortMapping: "8787:8787",
	})
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) addDisk(name string, users ...string) {
	e.t.Helper()
	e.g.disks[name] = gcloud.DiskInfo{Status: "READY", SizeGB: "50", DiskType: "pd-ssd", Users: users}
	err := config.WriteDiskTFVars(filepath.Join(config.DiskDir(name), "terraform.tfvars"),
		config.DiskConfig{Name: name, ProjectID: "proj", Zone: "us-central1-a", DiskType: "pd-ssd", SizeGB: "50"})
	if err != nil {
		e.t.Fatal(err)
	}
}

const (
	vmA = `{"name":"a","status":"RUNNING","project_id":"proj","region":"us-central1","zone":"us-central1-a",
		"machine_type":"e2-small","image":"debian-12-v1","image_project":"debian-cloud","boot_disk_gb":20,
		"username":"ann","user_domain":"example.com","ports":[{"local":8787,"remote":8787}],
		"disks":[{"name":"d","size_gb":50,"mode":"rw"}],"tunnels":[` + tunnelA + `]}`
	tunnelA = `{"vm":"a","local_port":8787,"remote_port":8787,"pid":42,"url":"http://localhost:8787"}`
	diskD   = `{"name":"d","status":"READY","project_id":"proj","zone":"us-central1-a","type":"pd-ssd","size_gb":50,"attached_to":["a"]}`
)

func TestHelp(t *testing.T) {
	e := setup(t)
	e.want(exitOK, "--help")
	overall := e.out
	for _, c := range commands() {
		e.contains("overall help", overall, c.name)
		words := strings.Fields(c.name)
		e.want(exitOK, append(words, "--help")...)
		help := e.out
		e.contains(c.name+" help", help, "vmup "+c.name)
		e.contains(c.name+" help", help, "--json")
		if strings.Contains(help, "-y, --yes") != c.asks {
			t.Errorf("%s: --yes in help should be %v", c.name, c.asks)
		}
		e.want(exitOK, append([]string{"help"}, words...)...)
		if e.out != help {
			t.Errorf("'help %s' differs from '%s --help'", c.name, c.name)
		}
		if len(words) == 2 {
			e.want(exitOK, words[0], "-h")
			e.contains(words[0]+" help", e.out, c.name)
		}
	}
}

func TestUsageErrors(t *testing.T) {
	e := setup(t)
	e.addVM("a", "RUNNING")
	e.addDisk("d")
	for _, line := range []string{
		"nope", "vm", "vm nope", "vm --json", "vm status", "vm status a b", "vm list --nope", "status extra",
		"vm create x --boot-disk-size big", "vm stop", "vm stop a --all",
		"disk resize d", "disk detach d", "disk detach d a --all", "disk attach d",
		"transfer up a x", "settings get nope", "settings set nope x", "settings set data-dir",
		"settings set image-project x --move", "ssh", "ssh a", "tunnel start", "doctor x", "vm list --yes",
	} {
		e.wantError(exitUsage, "usage", strings.Fields(line)...)
	}
	for _, line := range []string{
		"vm create x --image p/i --zone nope", "vm create x --image p/i --ports 80", "vm create x --image p/i --ports 80:99999",
		"vm create x --image p/i --boot-disk-size 1", "vm create X --image p/i", "vm create x", "vm create x --image nope",
		"disk create d2 --size 1", "disk resize d --size 10", "disk attach d a --mode x",
		"transfer up a /does/not/exist y",
	} {
		e.wantError(exitUsage, "invalid", strings.Fields(line)...)
	}
	e.want(exitUsage, "vm", "status")
	e.contains("hint", e.err, "Run 'vmup vm status --help'")
	if e.out != "" {
		t.Errorf("stdout: %q", e.out)
	}
}

func TestReadCommands(t *testing.T) {
	e := setup(t)
	e.wantJSON(exitOK, `{"vms":[],"disks":[]}`, "status")
	e.wantJSON(exitOK, `{"tunnels":[]}`, "tunnel", "list")

	e.addVM("a", "RUNNING")
	e.addDisk("d", "a")
	e.tun.up["a"] = map[string]int{"8787:8787": 42}
	e.wantJSON(exitOK, `{"vms":[`+vmA+`]}`, "vm", "list")
	e.wantJSON(exitOK, vmA, "vm", "status", "a")
	e.wantJSON(exitOK, `{"disks":[`+diskD+`]}`, "disk", "list")
	e.wantJSON(exitOK, `{"vms":[`+vmA+`],"disks":[`+diskD+`]}`, "status")
	e.wantJSON(exitOK, `{"tunnels":[`+tunnelA+`]}`, "tunnel", "list")
	e.wantJSON(exitOK, `{"tunnels":[`+tunnelA+`]}`, "tunnel", "list", "a")

	e.want(exitOK, "status")
	e.contains("text", e.out, "8787:8787")
	e.contains("text", e.out, "50 GB")
	e.want(exitOK, "vm", "status", "a")
	if strings.Contains(e.out, "secret") {
		t.Error("password shown unasked")
	}
	e.want(exitOK, "vm", "status", "--show-password", "a")
	e.contains("text", e.out, "secret")

	e.wantError(exitError, "not_found", "vm", "status", "x")
	e.wantError(exitError, "not_found", "tunnel", "list", "x")
	e.g.missing = true
	e.wantError(exitError, "gcloud_missing", "vm", "list")
	e.want(exitOK, "tunnel", "list")
}

func TestDoctor(t *testing.T) {
	e := setup(t)
	e.wantJSON(exitOK, `{"ok":true,"gcloud_installed":true,"logged_in":true,"application_default_credentials":true,"terraform_path":""}`, "doctor")
	e.g.noAuth = true
	e.wantJSON(exitError, `{"error":{"kind":"not_logged_in","message":"not logged in to Google Cloud: run 'gcloud auth login'"},
		"result":{"ok":false,"gcloud_installed":true,"logged_in":false,"application_default_credentials":true,"terraform_path":""}}`, "doctor")
	e.want(exitError, "doctor")
	e.contains("text", e.out, "missing")
}

func TestVMCreate(t *testing.T) {
	e := setup(t)
	e.g.status["x"] = "RUNNING" // as it will be once created
	e.g.standard = []core.Image{
		{Project: "debian-cloud", Name: "debian-12-v1", Family: "debian-12"},
		{Project: "debian-cloud", Name: "debian-12-v2", Family: "debian-12"},
	}
	create := []string{"vm", "create", "x", "--zone", "europe-west1-b", "--image", "debian-12", "--ports", "8080:80"}

	e.wantError(exitDeclined, "declined", create...)
	e.contains("hint", e.err, "--yes")
	if _, err := core.LoadVM("x"); err == nil {
		t.Fatal("created without confirmation")
	}

	e.wantJSON(exitOK, `{"vm":"x","status":"RUNNING","tunnels":[{"vm":"x","local_port":8080,"remote_port":80,"pid":42,"url":"http://localhost:8080"}]}`,
		append(create, "-y")...)
	cfg, err := core.LoadVM("x")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Password == "" || cfg.Timestamp == "" {
		t.Errorf("nothing generated: %+v", cfg)
	}
	cfg.Password, cfg.Timestamp = "", ""
	if want := (config.Config{Username: "ann", UserDomain: "example.com", ProjectID: "proj", VMName: "x",
		Image: "debian-12-v2", ImageProject: "debian-cloud", Region: "europe-west1", Zone: "europe-west1-b",
		MachineType: "e2-highmem-2", BootDiskSize: "20", PortMapping: "8080:80"}); cfg != want {
		t.Errorf("got  %+v\nwant %+v", cfg, want)
	}
	e.wantError(exitError, "exists", append(create, "-y")...)

	// The instance is not there, so an earlier attempt must have failed.
	delete(e.g.status, "x")
	e.want(exitOK, append(create, "-y")...)

	// Creating a VM again never replaces one that turns out to be there.
	e.g.status["x"], e.g.unlisted = "RUNNING", "x"
	e.wantError(exitError, "exists", append(create, "-y", "--boot-disk-size", "10")...)

	e.g.own = []core.Image{{Project: "mine", Name: "first"}}
	e.want(exitOK, "vm", "create", "y", "-y")
	if cfg, _ := core.LoadVM("y"); cfg.ImageProject != "mine" || cfg.Image != "first" {
		t.Errorf("default image %s/%s", cfg.ImageProject, cfg.Image)
	}
}

func TestVMCreateFails(t *testing.T) {
	e := setup(t)
	e.tf.err = errors.New("quota")
	e.wantError(exitError, "terraform", "vm", "create", "x", "--image", "p/i", "--yes")

	e.tf.err = nil
	e.g.status["z"] = "RUNNING"
	e.want(exitError, "vm", "create", "z", "--image", "p/i", "--yes", "--ports", "666:80,8080:80")
	e.contains("text", e.out, "failed: port in use")
	e.contains("error", e.err, "could not start 1 of 2 tunnels: 666:80")
}

func TestConfirmOnTerminal(t *testing.T) {
	e := setup(t)
	e.addVM("a", "RUNNING")
	e.interactive = true
	for _, answer := range []string{"n\n", "\n", ""} {
		e.in = strings.NewReader(answer)
		e.want(exitDeclined, "vm", "destroy", "a")
	}
	e.contains("question", e.err, "[y/N]")
	e.in = strings.NewReader("y\n")
	e.want(exitOK, "vm", "destroy", "a")

	e.in = strings.NewReader("yes\n")
	e.want(exitOK, "vm", "create", "b", "--image", "p/i")
	e.contains("plan", e.err, "$0.250/hour")

	// An interrupt ends the wait for an answer.
	r, w := io.Pipe()
	defer w.Close()
	e.in = r
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(20*time.Millisecond, cancel)
	if code := e.runCtx(ctx, "vm", "destroy", "b"); code == exitOK {
		t.Error("destroyed on interrupt")
	}
}

func TestVMStartStopDestroy(t *testing.T) {
	e := setup(t)
	e.addVM("a", "TERMINATED")
	e.wantJSON(exitOK, `{"vm":"a","already_running":false,"tunnels":[`+tunnelA+`]}`, "vm", "start", "a")
	e.wantJSON(exitOK, `{"vm":"a","stopped":true}`, "vm", "stop", "a")

	e.addVM("b", "RUNNING")
	e.wantError(exitDeclined, "declined", "vm", "stop", "--all")
	e.addVM("stuck", "RUNNING")
	e.wantJSON(exitError, `{"error":{"kind":"error","message":"1 VM(s) may still be running"},
		"result":{"vms":[{"vm":"a","stopped":false},{"vm":"b","stopped":true},{"vm":"stuck","stopped":false,"error":"cannot stop"}]}}`,
		"vm", "stop", "--all", "--yes")

	e.wantError(exitDeclined, "declined", "vm", "destroy", "a")
	e.wantJSON(exitOK, `{"vm":"a","destroyed":true}`, "vm", "destroy", "a", "-y")
	e.wantError(exitError, "not_found", "vm", "destroy", "a", "-y")
}

func TestBusy(t *testing.T) {
	e := setup(t)
	e.addVM("a", "RUNNING")
	e.tf.onApply = func(context.Context) {
		inner := *e
		inner.wantError(exitBusy, "busy", "vm", "destroy", "x", "-y")
		inner.contains("holder", inner.out, `"front_end": "cli"`)
	}
	e.want(exitOK, "vm", "create", "x", "--image", "p/i", "-y")
}

func TestTunnels(t *testing.T) {
	e := setup(t)
	e.addVM("a", "TERMINATED")
	e.wantError(exitError, "not_running", "tunnel", "start", "a")
	e.g.status["a"] = "RUNNING"
	e.wantJSON(exitOK, `{"tunnels":[`+tunnelA+`]}`, "tunnel", "start", "a")
	e.wantJSON(exitOK, `{"vm":"a","stopped":true}`, "tunnel", "stop", "a")
	e.wantJSON(exitOK, `{"tunnels":[]}`, "tunnel", "list")
}

func TestDisks(t *testing.T) {
	e := setup(t)
	e.addVM("a", "RUNNING")
	create := []string{"disk", "create", "new", "--size", "100", "--type", "pd-ssd"}
	e.wantError(exitDeclined, "declined", create...)
	e.wantJSON(exitOK, `{"disk":"new","project_id":"proj","zone":"us-central1-a","type":"pd-ssd","size_gb":100}`, append(create, "-y")...)

	e.g.disks["old"] = gcloud.DiskInfo{SizeGB: "30", DiskType: "pd-standard"}
	e.wantJSON(exitOK, `{"disk":"old","project_id":"proj","zone":"us-central1-a","type":"pd-standard","size_gb":30}`, "disk", "import", "old")

	e.addDisk("d")
	e.wantError(exitDeclined, "declined", "disk", "resize", "d", "--size", "60")
	e.wantJSON(exitOK, `{"disk":"d","project_id":"proj","zone":"us-central1-a","type":"pd-ssd","size_gb":60}`, "disk", "resize", "d", "--size", "60", "-y")

	e.wantError(exitDeclined, "declined", "disk", "attach", "d", "a", "--format")
	e.wantJSON(exitOK, `{"disk":"d","vm":"a","attached":true,"formatted":true,"mounted":true,"mount_point":"/mnt/disks/d"}`, "disk", "attach", "d", "a")
	e.wantJSON(exitOK, `{"disk":"d","vm":"a","attached":true,"formatted":false,"mounted":false}`, "disk", "attach", "d", "a", "--no-mount", "--mode", "ro")
	if want := []string{"attach d a rw", "own ann", "attach d a ro"}; !slices.Equal(e.g.calls, want) {
		t.Errorf("calls %q, want %q", e.g.calls, want)
	}
	e.g.failFormat = true
	e.wantJSON(exitError, `{"error":{"kind":"error","message":"disk attached but not mounted: format failed"},
		"result":{"disk":"d","vm":"a","attached":true,"formatted":false,"mounted":false}}`, "disk", "attach", "d", "a")

	e.wantJSON(exitOK, `{"disk":"d","vm":"a","detached":true}`, "disk", "detach", "d", "a")
	e.addDisk("d", "a", "stuck")
	e.wantJSON(exitError, `{"error":{"kind":"error","message":"could not detach disk 'd' from 1 of 2 VMs"},
		"result":{"results":[{"disk":"d","vm":"a","detached":true},{"disk":"d","vm":"stuck","detached":false,"error":"cannot detach"}]}}`,
		"disk", "detach", "d", "--all")

	e.wantError(exitDeclined, "declined", "disk", "delete", "d")
	e.wantError(exitError, "attached", "disk", "delete", "d", "-y")
	e.addDisk("d")
	e.wantJSON(exitOK, `{"disk":"d","deleted":true}`, "disk", "delete", "d", "-y")
}

func TestTransfer(t *testing.T) {
	e := setup(t)
	e.addVM("a", "RUNNING")
	file := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	e.wantJSON(exitOK, `{"vm":"a","direction":"upload","local":`+quote(file)+`,"remote":"~/f"}`, "transfer", "up", "a", file, "~/f")
	if want := (core.TransferSpec{Direction: core.Upload, Local: file, Remote: "~/f"}); e.g.copied != want {
		t.Errorf("copied %+v", e.g.copied)
	}
	e.wantJSON(exitOK, `{"vm":"a","direction":"download","local":"here","remote":"data"}`, "transfer", "down", "-r", "a", "data", "--compress", "here")
	if want := (core.TransferSpec{Direction: core.Download, Local: "here", Remote: "data", Recurse: true, Compress: true}); e.g.copied != want {
		t.Errorf("copied %+v", e.g.copied)
	}
	e.want(exitOK, "transfer", "down", "a", "--", "-odd", "here")
	if e.g.copied.Remote != "-odd" {
		t.Errorf("copied %+v", e.g.copied)
	}
}

func quote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestSSH(t *testing.T) {
	e := setup(t)
	e.addVM("a", "RUNNING")
	e.want(exitOK, "ssh", "a")
	if e.out != "gcloud compute ssh a\n" {
		t.Errorf("got %q", e.out)
	}
	if runtime.GOOS != "windows" {
		e.session = exec.Command("/bin/sh", "-c", "exit 42").Run()
		if e.want(42, "ssh", "a"); e.err != "" {
			t.Errorf("stderr: %q", e.err)
		}
	}
	e.session = exec.ErrNotFound
	e.want(exitError, "ssh", "a")

	e.wantJSON(exitOK, `{"vm":"a","terminal":"kitty"}`, "ssh", "a", "--in", "kitty")
	if e.opened != "kitty" {
		t.Errorf("opened %q", e.opened)
	}
	e.want(exitOK, "ssh", "a", "--in", "preferred")
	if e.contains("text", e.out, "in Kitty"); e.opened != "" {
		t.Errorf("opened %q", e.opened)
	}
	e.wantError(exitError, "not_found", "ssh", "b", "--in", "kitty")
}

func TestSettings(t *testing.T) {
	e := setup(t)
	e.addVM("a", "RUNNING")
	base, dir := config.BaseDir(), filepath.Join(t.TempDir(), "data")
	e.wantJSON(exitOK, `{"data_dir":`+quote(base)+`,"image_project":"`+config.DefaultImageProject+`","terminal":"automatic","tailscale_secret":""}`, "settings", "get")
	e.wantJSON(exitOK, `{"terminal":"automatic"}`, "settings", "set", "terminal", "automatic")
	e.wantError(exitUsage, "invalid", "settings", "set", "terminal", "nope")
	e.wantJSON(exitOK, `{"image_project":""}`, "settings", "set", "image-project", "")
	e.wantJSON(exitOK, `{"image_project":""}`, "settings", "get", "image-project")

	secret := "projects/p/secrets/tailscale"
	e.wantJSON(exitOK, `{"tailscale_secret":`+quote(secret)+`}`, "settings", "set", "tailscale-secret", secret)
	e.wantError(exitUsage, "invalid", "settings", "set", "tailscale-secret", "tskey-client-x")
	e.wantJSON(exitOK, `{"tailscale_secret":`+quote(secret)+`}`, "settings", "get", "tailscale-secret")

	e.wantError(exitDeclined, "declined", "settings", "set", "data-dir", dir, "--move")
	e.wantJSON(exitOK, `{"data_dir":`+quote(dir)+`}`, "settings", "set", "data-dir", dir, "--move", "-y")
	e.want(exitOK, "vm", "status", "a")
	e.want(exitOK, "settings", "get", "data-dir")
	if e.out != dir+"\n" {
		t.Errorf("got %q", e.out)
	}
}

// An interrupt must not reach a terraform step that is changing something.
func TestInterruptedTerraformFinishes(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	kill, killNow := context.WithCancel(context.Background())
	defer killNow()
	tf := &fakeTerraform{onApply: func(got context.Context) {
		cancel()
		if got.Err() != nil {
			t.Error("the first interrupt reached terraform")
		}
		killNow()
		if got.Err() == nil {
			t.Error("the second one did not")
		}
	}}
	ws, err := patientTerraform{tf, kill, io.Discard}.Open("", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := ws.Apply(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
	if err := ws.Apply(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("started after the interrupt: %v", err)
	}
}
