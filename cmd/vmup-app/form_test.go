//go:build !linux || desktop

package main

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/vindhyadatascience/vmup/internal/core"
	"github.com/vindhyadatascience/vmup/internal/desktop"
	"github.com/vindhyadatascience/vmup/internal/fakecloud"
)

// testForm is a form with all there is to choose from read.
func testForm(edit string) *vmForm {
	f := newVMForm(edit)
	f.fill(desktop.VMConfig{Name: "a", Username: "demo", UserDomain: "example.com", Project: "example-project", Image: "debian-12", ImageProject: "debian-cloud",
		Region: "us-central1", Zone: "us-central1-a", MachineType: "e2-standard-2", BootDiskGB: "20", Ports: "8787:8787", PortLabels: "8787:RStudio"})
	f.asked = [2]string{"example-project", "us-central1-a"}
	f.zones = map[string][]string{"us-central1": {"us-central1-a"}}
	f.machines = &desktop.MachineTypes{Types: []desktop.MachineType{{Name: "e2-standard-2", Arch: "X86_64", CPUs: 2, MemoryGB: 8}, {Name: "t2a", Arch: "ARM64"}}}
	arch := "X86_64"
	f.images, f.arch = &desktop.Images{}, &arch
	return f
}

func TestFormKeepsConfig(t *testing.T) {
	for _, edit := range []string{"", "a"} {
		f := testForm(edit)
		if got := f.config(); got != f.saved {
			t.Errorf("edit %q: %+v, want %+v", edit, got, f.saved)
		}
		if first := f.check(); first != "" {
			t.Errorf("edit %q: wrong at %s", edit, first)
		}
	}
}

func TestFormChecks(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*vmForm)
		wrong  []string
	}{
		{"empty", func(f *vmForm) { f.name.Set(" "); f.project.Set(""); f.user.Set("") }, []string{"form-name", "form-project", "form-user"}},
		{"small disk", func(f *vmForm) { f.disk.Set("9") }, []string{"form-disk"}},
		{"no number", func(f *vmForm) { f.disk.Set("20 GB") }, []string{"form-disk"}},
		{"zone elsewhere", func(f *vmForm) { f.zone.Set("europe-west1-b") }, []string{"form-zone"}},
		{"no type", func(f *vmForm) { f.machine.Set("") }, []string{"form-type"}},
		{"no domain", func(f *vmForm) { f.domain.Set("") }, nil},
	} {
		f := testForm("")
		test.change(f)
		first := f.check()
		var wrong []string
		for _, p := range formProblems {
			if f.problems[p.field].Get() != "" {
				wrong = append(wrong, p.field)
			}
		}
		if !slices.Equal(wrong, test.wrong) || len(wrong) > 0 && first != wrong[0] {
			t.Errorf("%s: wrong %v, first %q, want %v", test.name, wrong, first, test.wrong)
		}
	}
}

func TestRefusalIsAtItsField(t *testing.T) {
	for _, test := range []struct {
		edit  string
		err   error
		field string
	}{
		{"", &core.InvalidConfigError{Field: "VM name", Reason: "it is taken"}, "form-name"},
		{"", &core.InvalidConfigError{Field: "boot disk size", Reason: "it is small"}, "form-disk"},
		{"a", &core.InvalidConfigError{Field: "zone", Reason: "it is empty"}, ""}, // no such field when editing
		{"", &core.InvalidConfigError{Field: "Tailscale secret", Reason: "it is odd"}, ""},
		{"", errors.New("no network"), ""},
	} {
		f := testForm(test.edit)
		if got := f.refuse(test.err); got != test.field {
			t.Errorf("%v: at %q, want %q", test.err, got, test.field)
		}
		if atTop := f.problem.Get() != ""; atTop != (test.field == "") {
			t.Errorf("%v: said at the top: %v", test.err, atTop)
		}
	}
}

// What core can say is wrong has to have a field, under core's name for it.
func TestCoreNamesFields(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, p := range formProblems {
		if p.core == "user domain" { // may be empty
			continue
		}
		f := testForm("")
		var err error
		switch p.core {
		case "ports":
			err = core.CheckPortMapping("x")
		default:
			c := f.config()
			for field, v := range map[string]*string{"VM name": &c.Name, "project ID": &c.Project, "region": &c.Region, "zone": &c.Zone, "image project": &c.ImageProject,
				"image": &c.Image, "machine type": &c.MachineType, "boot disk size": &c.BootDiskGB, "username": &c.Username} {
				if field == p.core {
					*v = ""
				}
			}
			_, err = (&desktop.App{}).PlanVM(t.Context(), c, true)
		}
		if got := f.refuse(err); got != p.field {
			t.Errorf("%s: %v is at %q, want %q", p.core, err, got, p.field)
		}
	}
}

func TestPortRows(t *testing.T) {
	type row struct{ local, remote, label string }
	for _, test := range []struct {
		name          string
		rows          []row
		ports, labels string
		first         string
	}{
		{"none", nil, "", "", ""},
		{"empty row", []row{{"", " ", ""}}, "", "", ""},
		{"two", []row{{"8787", "8787", "RStudio"}, {"9000", "80", ""}}, "8787:8787,9000:80", "8787:RStudio", ""},
		{"the same port on the VM", []row{{" 8888 ", "", "My app"}}, "8888:8888", "8888:My app", ""},
		{"no local", []row{{"", "80", ""}}, ":80", "", "form-port-1-local"},
		{"too large", []row{{"65536", "80", ""}}, "65536:80", "", "form-port-1-local"},
		{"zero", []row{{"80", "0", ""}}, "80:0", "", "form-port-1-remote"},
		{"used twice", []row{{"80", "1", ""}, {"080", "2", ""}}, "80:1,080:2", "", "form-port-2-local"},
		{"the same port of the VM twice", []row{{"80", "1", ""}, {"81", "1", ""}}, "80:1,81:1", "", ""},
		{"label with a comma", []row{{"80", "1", "a,b"}}, "80:1", "80:a,b", "form-port-1-label"},
	} {
		f := testForm("")
		f.ports, f.lastPort = nil, 0
		for _, r := range test.rows {
			f.addPort(r.local, r.remote, r.label)
		}
		if ports, labels := f.portConfig(); ports != test.ports || labels != test.labels {
			t.Errorf("%s: %q, %q", test.name, ports, labels)
		}
		if first := f.check(); first != test.first {
			t.Errorf("%s: wrong at %q, want %q", test.name, first, test.first)
		}
	}
	f := testForm("")
	if got := f.offered(); got != "Jupyter " {
		t.Errorf("offered %q beside RStudio", got)
	}
	if got := f.freePort("8787"); got != "8788" {
		t.Errorf("free port %s", got)
	}
}

func TestMachineFor(t *testing.T) {
	types := []desktop.MachineType{{Name: "x1", Arch: "X86_64"}, {Name: "arm", Arch: "ARM64"}, {Name: "x2", Arch: "X86_64"}}
	for _, test := range []struct {
		arch, was string
		create    bool
		want      string
	}{
		{"X86_64", "x2", true, "x2"},
		{"ARM64", "x2", true, "arm"},
		{"X86_64", "gone", true, "x1"},
		{"RISCV", "x2", true, ""},
		{"", "arm", true, "arm"},
		{"X86_64", "gone", false, "gone"}, // perhaps it is only not listed
		{"X86_64", "arm", false, ""},      // sure not to work, and not for us to choose
	} {
		if got := machineFor(types, test.arch, test.was, test.create); got != test.want {
			t.Errorf("%+v: %q", test, got)
		}
	}
	if got := machineFor(nil, "", "x1", true); got != "x1" {
		t.Errorf("nothing listed: %q", got)
	}
}

func TestZoneIn(t *testing.T) {
	zones := []string{"r-b", "r-c"}
	for old, want := range map[string]string{"q-c": "r-c", "q-a": "r-b", "": "r-b"} {
		if got := zoneIn(zones, "r", old); got != want {
			t.Errorf("from %q to %q, want %q", old, got, want)
		}
	}
}

func TestFormWaits(t *testing.T) {
	if got := testForm("").waiting(); got != "" {
		t.Errorf("all is read, but %q", got)
	}
	for name, change := range map[string]func(*vmForm){
		"machines": func(f *vmForm) { f.machines = nil }, "images": func(f *vmForm) { f.images = nil }, "checking": func(f *vmForm) { f.checking = true },
	} {
		f := testForm("")
		if change(f); f.waiting() == "" {
			t.Errorf("%s: not waiting", name)
		}
	}
	f := testForm("a")
	if f.images = nil; f.waiting() != "" {
		t.Error("waiting for images that cannot change")
	}
	if f.arch = nil; f.waiting() == "" {
		t.Error("not waiting for what the image runs on")
	}
}

func TestPlanLines(t *testing.T) {
	say := func(p desktop.VMPlan) string {
		var out []string
		for _, l := range planLines(p, "") {
			out = append(out, l.name+": "+l.value)
		}
		return strings.Join(out, "\n")
	}
	c := testForm("").config()
	c.Ports, c.PortLabels = "8787:8787,9000:80", "8787:RStudio"
	got := say(desktop.VMPlan{Config: c, Create: true})
	for _, want := range []string{"Ports: localhost:8787, RStudio\nlocalhost:9000 to port 80", "Access for: demo@example.com", "Image: debian-12 (debian-cloud)"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q is not in %s", want, got)
		}
	}
	got = say(desktop.VMPlan{Config: c, Changes: []desktop.Change{{Field: "port mapping", From: "", To: "1:1,2:2"}, {Field: "port labels", From: "1:My app", To: ""}}})
	if want := "Ports: none → 1:1, 2:2\nPort labels: 1 My app → none"; got != want {
		t.Errorf("changes: %q, want %q", got, want)
	}
	if got := say(desktop.VMPlan{Config: c}); !strings.Contains(got, "None.") {
		t.Errorf("no changes: %q", got)
	}
}

// The form is laid out for real, so that an element the toolkit refuses shows.
func TestFormPage(t *testing.T) {
	s, _ := pressScreen(t)
	for _, edit := range []string{"", "a"} {
		s.form = testForm(edit)
		s.go_(place{page: pageForm, vm: edit})
		s.ui.Flush()
		for _, id := range []string{"form-type", "form-disk", "form-port-1-local", "form-user"} {
			if _, ok := s.ui.Lookup(id); !ok {
				t.Errorf("edit %q: no %s", edit, id)
			}
		}
		s.addPort(s.form, "", "", "")
		if got := s.ui.Focused(); got != "form-port-2-local" {
			t.Errorf("edit %q: the keyboard is at %q after adding a port", edit, got)
		}
		s.removePort(s.form, s.form.ports[0])
		if _, ok := s.ui.Lookup("form-port-1-local"); ok || len(s.form.ports) != 1 {
			t.Errorf("edit %q: the port is still there", edit)
		}
		s.form.disk.Set("1")
		s.reviewForm()
		if w, ok := s.ui.Lookup("form-disk"); !ok || !w.Invalid || s.ui.Focused() != "form-disk" {
			t.Errorf("edit %q: the wrong disk size is not pointed out", edit)
		}
	}
	s.form = testForm("")
	s.form.images, s.form.zones, s.form.zonesProblem = &desktop.Images{Notice: "no images"}, map[string][]string{}, "no access"
	s.go_(place{page: pageForm})
	for _, id := range []string{"form-image-notice", "form-image-project", "form-image", "form-zone"} {
		if w, ok := s.ui.Lookup(id); !ok || strings.HasSuffix(id, "image") && w.Kind != fluidui.InputKind {
			t.Errorf("with nothing to choose from: no %s to type in", id)
		}
	}
	s.form = newVMForm("a")
	s.form.broken = "It is gone."
	s.render()
	if _, ok := s.ui.Lookup("form-back"); !ok {
		t.Error("no way out of a VM that cannot be edited")
	}
}

func TestDestroyTakesTheName(t *testing.T) {
	s, _ := pressScreen(t)
	s.setState(desktop.State{Seq: 9, Loaded: true, VMs: s.state.VMs, Question: &desktop.Question{ID: 1, Title: "Destroy a?", Confirm: "Destroy VM", TypeName: "a"}})
	s.ui.Flush()
	if got := s.ui.Focused(); got != "question-name" {
		t.Errorf("the keyboard is at %q", got)
	}
	if ok, _ := s.ui.Lookup("question-ok"); !ok.Disabled {
		t.Error("it can be destroyed without its name")
	}
}

func TestAlsoUses(t *testing.T) {
	s := testScreen(desktop.State{VMs: []desktop.VM{{Name: "a", Ports: []desktop.Port{{Local: "8787", Remote: "8787"}}}, {Name: "b", Ports: []desktop.Port{{Local: "9000", Remote: "80"}}}}})
	f := testForm("a")
	if got := s.alsoUses(f, f.ports[0]); got != "" {
		t.Errorf("the VM's own port is in the way of %q", got)
	}
	if got := s.alsoUses(f, f.addPort("9000", "", "")); got != "b" {
		t.Errorf("9000 is used by %q, want b", got)
	}
	if got := s.alsoUses(testForm(""), f.ports[0]); got != "a" {
		t.Errorf("8787 is used by %q, want a", got)
	}
}

// The review warns before a VM is replaced, and only then.
func TestReviewBootDisk(t *testing.T) {
	s := cloudScreen(t, func(*fakecloud.Cloud) {})
	for size, replaces := range map[string]bool{"50": false, "10": true} {
		s.form = testForm("analysis")
		s.form.name.Set("analysis")
		s.form.disk.Set(size)
		s.go_(place{page: pageForm, vm: "analysis"})
		s.reviewForm()
		until(t, s, "the review", func() bool { return s.has("plan-ok") })
		if s.has("plan-replaces") != replaces {
			t.Errorf("%s GB: the review warns: %v, want %v", size, !replaces, replaces)
		}
		s.closeDialog()
		s.ui.Flush()
	}
}
