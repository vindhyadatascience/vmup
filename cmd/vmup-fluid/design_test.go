//go:build !linux || desktop

package main

import (
	"image/color"
	"math"
	"slices"
	"testing"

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
