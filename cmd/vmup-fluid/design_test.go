//go:build !linux || desktop

package main

import (
	"image/color"
	"math"
	"slices"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/vindhyadatascience/vmup/internal/core"
	"github.com/vindhyadatascience/vmup/internal/desktop"
)

// contrast is WCAG's ratio of the luminances of two colours.
func contrast(a, b color.NRGBA) float64 {
	luminance := func(c color.NRGBA) float64 {
		part := func(v uint8) float64 {
			x := float64(v) / 255
			if x <= 0.04045 {
				return x / 12.92
			}
			return math.Pow((x+0.055)/1.055, 2.4)
		}
		return 0.2126*part(c.R) + 0.7152*part(c.G) + 0.0722*part(c.B)
	}
	x, y := luminance(a), luminance(b)
	return (max(x, y) + 0.05) / (min(x, y) + 0.05)
}

func TestTextIsLegible(t *testing.T) {
	family := look()
	for _, th := range []struct {
		name string
		p    palette
	}{{"light", lightPalette}, {"dark", darkPalette}} {
		theme := family.Light
		if th.p.dark {
			theme = family.Dark
		}
		check := func(what string, ink, on color.NRGBA) {
			t.Helper()
			if c := contrast(ink, on); c < 4.5 {
				t.Errorf("%s %s: contrast %.2f, want 4.5", th.name, what, c)
			}
		}
		for name, on := range map[string]color.NRGBA{"page": theme.Background, "card": theme.Card, "sidebar": theme.Sidebar, "popover": theme.Popover} {
			check("text on "+name, theme.Foreground, on)
			check("muted text on "+name, theme.MutedForeground, on)
			check("ok on "+name, th.p.ok, on)
			check("warn on "+name, th.p.warn, on)
			check("bad on "+name, th.p.bad, on)
			check("dim on "+name, th.p.dim, on)
		}
		check("primary button", theme.PrimaryForeground, theme.Primary)
		check("destructive button", theme.DestructiveForeground, theme.Destructive)
		check("selected row", theme.AccentForeground, theme.Accent)
		check("failure in selected row", th.p.bad, theme.Accent)
		check("failure banner", th.p.bad, th.p.badWash)
		check("text on failure banner", theme.Foreground, th.p.badWash)
		check("warning banner", th.p.warn, th.p.warnWash)
		check("detail on progress banner", theme.MutedForeground, th.p.infoWash)
		term := th.p.terminal()
		check("terminal", term.Foreground, term.Background)
		for i, c := range term.ANSI {
			// The shade closest to the background is for backgrounds.
			if !(th.p.dark && i == 0) {
				check("terminal colour", c, term.Background)
			}
		}
	}
}

// What is not text but has to be seen, such as the edge of a field, needs 3.
func TestEdgesAreVisible(t *testing.T) {
	family := look()
	for _, th := range []struct {
		name  string
		p     palette
		theme fluidui.Theme
	}{{"light", lightPalette, family.Light}, {"dark", darkPalette, family.Dark}} {
		check := func(what string, ink, on color.NRGBA) {
			t.Helper()
			if c := contrast(ink, on); c < 3 {
				t.Errorf("%s %s: contrast %.2f, want 3", th.name, what, c)
			}
		}
		theme := th.theme
		for name, on := range map[string]color.NRGBA{"page": theme.Background, "card": theme.Card, "sidebar": theme.Sidebar, "popover": theme.Popover, "muted": theme.Muted} {
			check("edge of a field on "+name, theme.Input, on)
			check("focus on "+name, theme.Ring, on)
		}
		check("focus on the selected row", theme.Ring, theme.Accent)
		for name, ink := range map[string]color.NRGBA{"running": th.p.ok, "stopped": th.p.dim, "changing": th.p.warn, "unknown": th.p.bad} {
			check(name+" in the selected row", ink, theme.Accent)
		}
		for name, wash := range map[string]color.NRGBA{"failure": th.p.badWash, "warning": th.p.warnWash, "progress": th.p.infoWash} {
			check("focus on the banner of a "+name, theme.Ring, wash)
			check("button on the banner of a "+name, theme.Input, wash)
		}
		term := th.p.terminal()
		check("terminal cursor", term.Cursor, term.Background)
	}
}

func testScreen(st desktop.State) *screen {
	s := newScreen()
	s.state = st
	return s
}

func TestSettle(t *testing.T) {
	st := desktop.State{Loaded: true, VMs: []desktop.VM{{Name: "a", State: desktop.VMStopped}, {Name: "b", State: desktop.VMRunning}},
		Terminals: []desktop.Terminal{{ID: 4, VM: "b"}, {ID: 7, VM: "b"}}}
	for _, test := range []struct {
		name     string
		at, want place
	}{
		{"first a running VM", place{page: pageWelcome}, place{pageMachine, "b", tabOverview}},
		{"the VM is gone", place{pageMachine, "c", tabFiles}, place{pageMachine, "b", tabOverview}},
		{"the terminal is gone", place{pageMachine, "b", "5"}, place{pageMachine, "b", "7"}},
		{"the last terminal is gone", place{pageMachine, "a", "5"}, place{pageMachine, "a", tabOverview}},
		{"nothing is gone", place{pageMachine, "b", "4"}, place{pageMachine, "b", "4"}},
	} {
		s := testScreen(st)
		s.at = test.at
		s.settle()
		if s.at != test.want {
			t.Errorf("%s: at %v, want %v", test.name, s.at, test.want)
		}
	}
}

func TestMachinesByCost(t *testing.T) {
	vm := func(name string, state desktop.VMState) desktop.VM { return desktop.VM{Name: name, State: state} }
	s := testScreen(desktop.State{VMs: []desktop.VM{vm("a", desktop.VMStopped), vm("b", desktop.VMRunning), vm("c", desktop.VMUnknown),
		vm("d", desktop.VMStopped), vm("e", desktop.VMChanging)}})
	order := func() (names []string, rows []sidebarVM) {
		for _, vm := range s.machines() {
			names, rows = append(names, vm.Name), append(rows, s.sidebarVM(vm))
		}
		return names, rows
	}
	names, rows := order()
	if want := []string{"b", "e", "c", "a", "d"}; !slices.Equal(names, want) {
		t.Errorf("order %v, want %v", names, want)
	}
	const row, group = rowHeight + rowGap, groupHeight + rowGap
	if top, ok := vmTop(rows, "a"); !ok || top != 3*row+3*group {
		t.Errorf("a at %v, %v", top, ok)
	}
	if top, ok := vmTop(rows[:2], "e"); !ok || top != row {
		t.Errorf("e in a list of one group at %v, %v", top, ok)
	}
	s.state.Ops = []desktop.Op{{ID: 1, VM: "d", Title: "Start d", Status: desktop.OpRunning}}
	if names, _ = order(); names[1] != "d" {
		t.Errorf("order %v, want d second, as it starts", names)
	}
}

// A title of a group must not be the last thing in sight of the palette's list.
func TestPaletteShowsNoBareTitle(t *testing.T) {
	for first := 1; first < 20; first++ {
		var ids []string
		for i := range 30 {
			ids = append(ids, string(rune('A'+i)))
		}
		group := func(id string) string {
			if int(id[0]-'A') < first {
				return "one"
			}
			return "two"
		}
		h := paletteList(ids, group)
		title := paletteGap + paletteTitle + float64(first)*paletteItem + 2*paletteGap // where the second one is
		if h > paletteMost || h < paletteMost-paletteItem-paletteTitle-2*paletteGap {
			t.Errorf("%d actions, then a title: %v high", first, h)
		}
		if h > title && h < title+paletteTitle+paletteItem/2 {
			t.Errorf("%d actions, then a title: %v high ends in or under the title at %v", first, h, title)
		}
	}
	if h := paletteList([]string{"a", "b"}, func(string) string { return "one" }); h != paletteMost {
		t.Errorf("a short list: %v", h)
	}
}

func TestFinished(t *testing.T) {
	for title, want := range map[string]string{
		"Start training": "Started training", "Log in to Google Cloud": "Logged in to Google Cloud",
		"Open tunnel 8787 to analysis": "Opened tunnel 8787 to analysis", "Set up application credentials": "Terraform can use your account now",
		"Frobnicate it": "Frobnicate it: done",
	} {
		if got := finished(title); got != want {
			t.Errorf("%q: %q, want %q", title, got, want)
		}
	}
}

func TestLoginIsSaidOnce(t *testing.T) {
	const what = "Log in."
	for _, test := range []struct {
		status        desktop.OpStatus
		kind, missing core.AuthKind
		want          string
	}{
		{desktop.OpDone, core.AuthLogin, core.AuthADC, "Logged in to Google Cloud. " + what},
		{desktop.OpDone, core.AuthLogin, core.AuthLogin, what}, // it ran out since
		{desktop.OpFailed, core.AuthLogin, core.AuthLogin, "The login did not finish. " + what},
		{desktop.OpRunning, core.AuthLogin, core.AuthLogin, what},
	} {
		if got := afterLogin(desktop.Op{Title: "Log in to Google Cloud", Login: test.kind, Status: test.status}, test.missing, what); got != test.want {
			t.Errorf("%+v: %q", test, got)
		}
	}
}

func TestTerminalBelowOverview(t *testing.T) {
	s := testScreen(desktop.State{VMs: []desktop.VM{{Name: "a", State: desktop.VMRunning}, {Name: "b", State: desktop.VMStopped}},
		Terminals: []desktop.Terminal{{ID: 1, VM: "a"}, {ID: 2, VM: "a"}, {ID: 3, VM: "b"}}})
	for _, test := range []struct {
		w, h float64
		at   place
		last int
		want int
	}{
		{1600, 1000, place{pageMachine, "a", tabOverview}, 0, 2},
		{1600, 1000, place{pageMachine, "a", tabOverview}, 1, 1},
		{1600, 600, place{pageMachine, "a", tabOverview}, 0, 0},
		{1040, 1000, place{pageMachine, "a", tabOverview}, 0, 0},
		{1600, 1000, place{pageMachine, "a", tabFiles}, 0, 0},
		{1600, 1000, place{pageMachine, "b", tabOverview}, 0, 0},
	} {
		s.width, s.height, s.at, s.last = test.w, test.h, test.at, map[string]int{"a": test.last}
		if got := s.below(); got != test.want {
			t.Errorf("%+v: %d", test, got)
		}
	}
}

func TestShownTerminals(t *testing.T) {
	s := testScreen(desktop.State{Terminals: []desktop.Terminal{{ID: 1, VM: "a"}, {ID: 2}, {ID: 3, VM: "a"}}})
	s.at = place{pageMachine, "a", "3"}
	if got := s.shown(); !slices.Equal(got, []int{3}) {
		t.Errorf("shown %v, want the one", got)
	}
	s.split = true
	if got := s.shown(); !slices.Equal(got, []int{1, 3}) {
		t.Errorf("split: shown %v, want 1 and 3", got)
	}
	s.width = compactBelow - 1
	if got := s.shown(); !slices.Equal(got, []int{3}) {
		t.Errorf("split in a narrow window: shown %v, want the one", got)
	}
}

func TestStatusInSidebar(t *testing.T) {
	vm := desktop.VM{Name: "a", State: desktop.VMRunning, Status: "RUNNING", Ports: []desktop.Port{{Up: true}, {}}}
	op := func(title string, status desktop.OpStatus) []desktop.Op {
		return []desktop.Op{{ID: 1, VM: "a", Title: title, Status: status}}
	}
	for _, test := range []struct {
		ops  []desktop.Op
		want string
	}{
		{nil, "Running · 1 tunnel"},
		{op("Stop a", desktop.OpRunning), "Stopping…"},
		{op("Stop a", desktop.OpFailed), "Stop failed"},
		{op("Create a", desktop.OpPartial), "Create partly failed"},
		{op("Stop a", desktop.OpDone), "Running · 1 tunnel"},
	} {
		s := testScreen(desktop.State{VMs: []desktop.VM{vm}, Ops: test.ops})
		if got := s.sidebarVM(vm).detail; got != test.want {
			t.Errorf("%v: %q, want %q", test.ops, got, test.want)
		}
	}
	s := testScreen(desktop.State{VMs: []desktop.VM{vm}, Ops: op("Stop a", desktop.OpRunning), Question: &desktop.Question{ID: 1}})
	if got := s.sidebarVM(vm).detail; got != "Running · 1 tunnel" {
		t.Errorf("while asking: %q", got)
	}
}
