//go:build !linux || desktop

package main

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/vindhyadatascience/vmup/internal/desktop"
	"github.com/vindhyadatascience/vmup/internal/fakecloud"
)

func TestMatches(t *testing.T) {
	of := map[string]string{"name": "Scratch", "zone": "us-central1-a", "vm": ""}
	for filter, want := range map[string]bool{
		"": true, " ": true, "scr": true, "SCR": true, "zone:us": true, "zone:scr": false, "scr zone:central": true, "scr europe": false,
		"vm:": true, "vm:a": false, "other:x": false, "name:": true,
	} {
		if got := matches(filter, of); got != want {
			t.Errorf("%q: %v", filter, got)
		}
	}
}

func TestDiskState(t *testing.T) {
	for _, test := range []struct {
		disk    desktop.DataDisk
		want    string
		trouble bool
	}{
		{desktop.DataDisk{Status: "READY"}, "Not attached", false},
		{desktop.DataDisk{Status: "READY", Users: []string{"a"}}, "Attached to a", false},
		{desktop.DataDisk{Status: "READY", Users: []string{"a", "b"}, ReadOnly: true}, "Attached read only to a, b", false},
		{desktop.DataDisk{Status: "UNKNOWN"}, "Not found in Google Cloud", true},
		{desktop.DataDisk{Status: "UNKNOWN", StatusError: "no network"}, "It could not be read: no network", true},
		{desktop.DataDisk{Status: "CREATING"}, "Being created", false},
	} {
		if got := diskState(test.disk); got != test.want || diskTrouble(test.disk) != test.trouble {
			t.Errorf("%+v: %q, trouble %v", test.disk, got, diskTrouble(test.disk))
		}
	}
}

func TestAttachable(t *testing.T) {
	vm := func(name, zone string, state desktop.VMState) desktop.VM {
		return desktop.VM{Name: name, Project: "p", Zone: zone, State: state}
	}
	disk := func(name string, ro bool, users ...string) desktop.DataDisk {
		return desktop.DataDisk{Name: name, Project: "p", Zone: "z", ReadOnly: ro, Users: users}
	}
	st := desktop.State{
		VMs:   []desktop.VM{vm("a", "z", desktop.VMRunning), vm("b", "z", desktop.VMRunning), vm("far", "y", desktop.VMRunning), vm("off", "z", desktop.VMStopped)},
		Disks: []desktop.DataDisk{disk("free", false), disk("taken", false, "a"), disk("shared", true, "a")},
	}
	for _, test := range []struct{ vm, disk, want string }{
		{"", "free", "a b / free"}, {"", "taken", " / "}, {"", "shared", "b / shared"},
		{"a", "", "a / free"}, {"b", "", "b / free shared"}, {"far", "", " / "}, {"off", "", " / "}, {"gone", "", " / "},
	} {
		vms, disks := attachable(st, test.vm, test.disk)
		var v, d []string
		for _, o := range vms {
			v = append(v, o.Name)
		}
		for _, o := range disks {
			d = append(d, o.Name)
		}
		if got := strings.Join(v, " ") + " / " + strings.Join(d, " "); got != test.want {
			t.Errorf("%q, %q: %s, want %s", test.vm, test.disk, got, test.want)
		}
	}
}

func TestDiskZones(t *testing.T) {
	zones := map[string][]string{"r": {"r-a", "r-b"}, "q": {"q-b", "q-c"}}
	f := newDiskForm(false, "p", "r-a")
	f.asked = "p"
	f.offer(zones, nil)
	if f.typed.Get() || f.region.Get() != "r" || len(f.zones.Get()) != 2 {
		t.Errorf("typed %v, region %s, zones %v", f.typed.Get(), f.region.Get(), f.zones.Get())
	}
	f.offer(nil, errors.New("no access"))
	if !f.typed.Get() || !strings.Contains(f.hint.Get(), "no access") {
		t.Errorf("without zones: typed %v, %s", f.typed.Get(), f.hint.Get())
	}
	f.zone.Set("q-c")
	if f.offer(zones, nil); f.region.Get() != "q" || f.zone.Get() != "q-c" {
		t.Errorf("after typing q-c: %s, %s", f.region.Get(), f.zone.Get())
	}
}

// diskScreen is a laid out screen on the pretend cloud, at its disks.
func diskScreen(t *testing.T) *screen {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home) // to have them restored
	t.Setenv("USERPROFILE", home)
	c, cloud, err := fakecloud.New(home, "app")
	if err != nil {
		t.Fatal(err)
	}
	cloud.Delay = 10 * time.Millisecond
	s, _ := pressScreen(t)
	s.state = desktop.State{}
	hooks := desktop.Hooks{StateChanged: s.setState, Emit: func(_ string, data any) {
		if lines, ok := data.([]desktop.Line); ok {
			s.addLines(lines)
		}
	}}
	if err := fakecloud.Hooks(&hooks, cloud); err != nil {
		t.Fatal(err)
	}
	s.svc = desktop.New(c, "test", hooks)
	s.svc.SetVisible(true)
	s.svc.Start()
	t.Cleanup(s.svc.Stop)
	s.go_(place{page: pageDisks})
	until(t, s, "the disks", func() bool { return len(s.state.Disks) == 2 })
	return s
}

// until runs the UI until ok.
func until(t *testing.T, s *screen, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		s.ui.Flush()
		if ok() {
			return
		}
		if time.Now().After(end) {
			t.Fatalf("never: %s; ops %+v", what, s.state.Ops)
		}
	}
}

func (s *screen) has(id string) bool {
	w, ok := s.ui.Lookup(id)
	return ok && !w.Hidden
}

// press presses a control with the keyboard. Without a renderer to measure text a
// button has no size to click on.
func press(t *testing.T, s *screen, id string) {
	t.Helper()
	if !s.ui.FocusWidget(id) {
		t.Fatalf("%s cannot be pressed", id)
	}
	s.ui.KeyDown(fluidui.KeySpace, false)
	s.ui.KeyUp(fluidui.KeySpace, false)
	s.ui.Flush()
}

func enter(t *testing.T, s *screen, id, value string) {
	t.Helper()
	if !s.ui.FocusWidget(id) || s.ui.SetSelection(id, 0, 1000) != nil {
		t.Fatalf("no field %s", id)
	}
	s.ui.TextInput(value)
	s.ui.Flush()
}

func says(s *screen, id string) string {
	if w, ok := s.ui.Lookup(id); ok && !w.Hidden {
		return w.Text
	}
	return ""
}

// value is the text in a field.
func value(s *screen, id string) string {
	_ = s.ui.SetSelection(id, 0, 1000)
	return s.ui.SelectedText(id)
}

func TestCreateDisk(t *testing.T) {
	s := diskScreen(t)
	s.newDisk(false)
	until(t, s, "the zones", func() bool {
		w, ok := s.ui.Lookup("newdisk-zone")
		return ok && len(w.Options) == 2
	})
	if got := s.ui.Focused(); got != "newdisk-name" {
		t.Errorf("the keyboard is at %q", got)
	}
	press(t, s, "newdisk-ok")
	if w, _ := s.ui.Lookup("newdisk-name"); !w.Invalid || says(s, "newdisk-name-problem") == "" {
		t.Error("a missing name is not pointed out")
	}
	enter(t, s, "newdisk-name", "results")
	if w, _ := s.ui.Lookup("newdisk-name"); w.Invalid || says(s, "newdisk-name-problem") != "" {
		t.Error("the problem outlasts the change")
	}
	enter(t, s, "newdisk-size", "5")
	press(t, s, "newdisk-ok")
	until(t, s, "what is wrong with the size", func() bool { return strings.Contains(says(s, "newdisk-size-problem"), "at least 10") })
	enter(t, s, "newdisk-size", "80")
	press(t, s, "newdisk-ok")
	until(t, s, "the review", func() bool { return s.has("diskplan-ok") })
	if got := says(s, "diskplan-note"); !strings.Contains(got, "$8.00") {
		t.Errorf("note %q", got)
	}
	press(t, s, "diskplan-back")
	until(t, s, "the form again", func() bool { return s.has("newdisk-size") })
	if got := value(s, "newdisk-name") + " " + value(s, "newdisk-size"); got != "results 80" {
		t.Errorf("after going back the form has %q", got)
	}
	s.ui.FocusWidget("newdisk-name")
	s.ui.KeyDown(fluidui.KeyEnter, false) // presses Review…
	until(t, s, "the review after Enter", func() bool { return s.has("diskplan-ok") })
	press(t, s, "diskplan-ok")
	until(t, s, "the disk", func() bool {
		return s.disk("results") != nil && s.diskOp("results") == nil && s.has("disk-results.attach")
	})
	if s.dialog != "" || s.at.page != pageDisks {
		t.Errorf("dialog %q, at %v", s.dialog, s.at)
	}
}

func TestNewDiskInAnotherRegion(t *testing.T) {
	s := diskScreen(t)
	f := newDiskForm(false, fakecloud.Project, "us-central1-b")
	s.openDiskForm(f)
	s.lookUpZones(f)
	until(t, s, "the zones", func() bool { return len(f.zones.Get()) == 2 })
	s.ui.Flush()
	s.ui.FocusWidget("newdisk-region")
	s.ui.KeyDown(fluidui.KeyEnter, false)
	s.ui.KeyDown(fluidui.KeyHome, false) // europe-west1
	s.ui.KeyDown(fluidui.KeyEnter, false)
	until(t, s, "the other region", func() bool { return f.region.Get() == "europe-west1" })
	s.ui.Flush()
	if got := f.zone.Get(); got != "europe-west1-b" {
		t.Errorf("zone %s", got)
	}
	if got, _ := s.ui.SelectValue("newdisk-zone"); got != "europe-west1-b" {
		t.Errorf("zone shown %s", got)
	}
	enter(t, s, "newdisk-project", " ")
	until(t, s, "a zone to type", func() bool { return s.ui.FocusWidget("newdisk-zone-typed") })
}

func TestImportDisk(t *testing.T) {
	s := diskScreen(t)
	s.newDisk(true)
	until(t, s, "the project", func() bool { return value(s, "newdisk-project") == fakecloud.Project })
	enter(t, s, "newdisk-name", "unmanaged")
	press(t, s, "newdisk-ok")
	until(t, s, "the disk", func() bool { d := s.disk("unmanaged"); return d != nil && d.SizeGB == "100" && s.diskOp(d.Name) == nil })
}

func TestAttachDetachGrowDelete(t *testing.T) {
	s := diskScreen(t)
	idle := func(disk string) bool { return s.disk(disk) != nil && s.diskOp(disk) == nil }

	s.attachDisk("analysis", "")
	s.ui.Flush()
	if got := value(s, "attach-point") + " " + value(s, "attach-owner"); got != "/mnt/disks/scratch demo" {
		t.Errorf("mounts at %q", got)
	}
	enter(t, s, "attach-point", "nowhere")
	press(t, s, "attach-ok")
	until(t, s, "what is wrong with the folder", func() bool { return says(s, "attach-point-problem") != "" })
	enter(t, s, "attach-point", "/data")
	enter(t, s, "attach-owner", "not a name")
	press(t, s, "attach-ok")
	until(t, s, "what is wrong with the owner", func() bool { return says(s, "attach-owner-problem") != "" })
	enter(t, s, "attach-owner", "demo")
	press(t, s, "attach-format")
	if got := says(s, "attach-ok"); got != "Format and attach…" {
		t.Errorf("the button says %q", got)
	}
	press(t, s, "attach-ok")
	until(t, s, "the question", func() bool { return s.state.Question != nil })
	if s.diskOp("scratch") != nil {
		t.Error("it is busy before the question is answered")
	}
	s.svc.Answer(s.state.Question.ID, true)
	until(t, s, "it is attached", func() bool { return idle("scratch") && slices.Equal(s.disk("scratch").Users, []string{"analysis"}) })

	s.detachFrom("analysis")
	s.ui.Flush()
	if got, _ := s.ui.SelectValue("detach-which"); got != allOfThem {
		t.Errorf("detaches %q", got)
	}
	press(t, s, "detach-ok")
	until(t, s, "both are detached", func() bool { return len(s.disk("scratch").Users)+len(s.disk("datasets").Users) == 0 })

	until(t, s, "it is free", func() bool { return idle("scratch") })
	s.resizeDisk(*s.disk("scratch"))
	s.ui.Flush()
	press(t, s, "resize-ok")
	until(t, s, "that it cannot stay as it is", func() bool { return strings.Contains(says(s, "resize-size-problem"), "only grow") })
	enter(t, s, "resize-size", "60")
	press(t, s, "resize-ok")
	until(t, s, "the review", func() bool { return s.has("diskplan-ok") })
	press(t, s, "diskplan-ok")
	until(t, s, "it is larger", func() bool { return idle("scratch") && s.disk("scratch").SizeGB == "60" })

	s.deleteDisk("scratch")
	until(t, s, "the question", func() bool { return s.state.Question != nil && s.state.Question.TypeName == "scratch" })
	s.svc.Answer(s.state.Question.ID, true)
	until(t, s, "it is gone", func() bool { return s.disk("scratch") == nil && !s.has("disk-scratch") })
}

// A disk that others share can only be shared, and nothing else is offered.
func TestAttachShared(t *testing.T) {
	s, _ := pressScreen(t)
	s.state.Disks = []desktop.DataDisk{{Name: "free", Status: "READY"}, {Name: "ref", Status: "READY", ReadOnly: true, Users: []string{"b"}}}
	s.attachDisk("a", "")
	s.ui.Flush()
	pick := func(key fluidui.Key) {
		s.ui.FocusWidget("attach-disk")
		s.ui.KeyDown(fluidui.KeyEnter, false)
		s.ui.KeyDown(key, false)
		s.ui.KeyDown(fluidui.KeyEnter, false)
		s.ui.Flush()
	}
	for _, test := range []struct {
		key           fluidui.Key
		access, point string
	}{{fluidui.KeyEnd, "ro", "/mnt/disks/ref"}, {fluidui.KeyHome, "rw", "/mnt/disks/free"}} {
		pick(test.key)
		access, _ := s.ui.SelectValue("attach-access")
		w, _ := s.ui.Lookup("attach-access")
		shared := test.access == "ro"
		if access != test.access || w.Disabled != shared || value(s, "attach-point") != test.point || s.has("attach-shared") != shared || s.has("attach-blank") == shared {
			t.Errorf("%s: access %s, disabled %v, at %s", test.point, access, w.Disabled, value(s, "attach-point"))
		}
	}
	s.state.Disks = nil
	s.attachDisk("a", "")
	if !s.has("attach-new") {
		t.Error("no way to a new disk where there is none")
	}
}

func TestDisksPage(t *testing.T) {
	s, _ := pressScreen(t)
	s.go_(place{page: pageDisks})
	if !s.has("no-disks-new") {
		t.Error("it does not say that there are no disks")
	}
	s.state.Ops = []desktop.Op{{ID: 3, Disk: "new", Title: "Create disk new", Status: desktop.OpRunning}}
	s.logs[3] = []desktop.Line{{Op: 3, Text: "Checking"}}
	s.render()
	if got := says(s, "disk-new.where"); got != "Create disk new… · Checking" || !s.has("disk-new.cancel") || !s.has("disks-import") {
		t.Errorf("a disk being made says %q", got)
	}
	s.state.Ops = nil
	for _, name := range []string{"a", "b", "c", "d", "e", "target"} {
		s.state.Disks = append(s.state.Disks, desktop.DataDisk{Name: name, Zone: "z", Project: "p", SizeGB: "10", Status: "READY"})
	}
	s.render()
	enter(t, s, "disks-filter", "name:target")
	if s.has("disk-a") || !s.has("disk-target") || s.ui.Focused() != "disks-filter" {
		t.Errorf("filtered: a %v, target %v, the keyboard at %q", s.has("disk-a"), s.has("disk-target"), s.ui.Focused())
	}
	enter(t, s, "disks-filter", "nothing")
	if !s.has("disks-none") {
		t.Error("it does not say that nothing matches")
	}
	s.state.Disks = s.state.Disks[:2]
	if s.render(); !s.has("disk-a") {
		t.Error("still filtered with nothing to clear it")
	}
}

// What core can say is wrong with a disk has to have a field, under core's name for it.
func TestCoreNamesDiskFields(t *testing.T) {
	s, _ := pressScreen(t)
	d := s.newDialogForm()
	for _, name := range []string{"disk name", "project ID", "zone", "disk size"} {
		d.field(name, name, name, "", "", fluidui.NewProperty(""), fluidui.Input())
	}
	cfg := desktop.DiskConfig{Name: "a", Project: "p", Zone: "z", Type: "pd-ssd", SizeGB: "10"}
	for field, v := range map[string]*string{"disk name": &cfg.Name, "project ID": &cfg.Project, "zone": &cfg.Zone, "disk size": &cfg.SizeGB} {
		old := *v
		*v = ""
		_, err := (&desktop.App{}).PlanDisk(t.Context(), cfg)
		*v = old
		d.refuse(err)
		if d.problem.Get() != "" {
			t.Errorf("%s: %v is not at a field", field, err)
		}
	}
}
