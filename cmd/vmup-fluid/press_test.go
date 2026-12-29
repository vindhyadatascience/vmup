//go:build !linux || desktop

package main

import (
	"testing"

	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/window"

	"github.com/vindhyadatascience/vmup/internal/desktop"
)

// pressScreen is a laid out screen without a window, that shows VM a of a and b,
// both running. send has it take the state with b's status changed.
func pressScreen(t *testing.T) (s *screen, send func(b desktop.VMState)) {
	t.Helper()
	s = newScreen()
	ui := fluidui.NewUI()
	if err := ui.AddTree(s.content()); err != nil {
		t.Fatal(err)
	}
	if err := ui.Layout(fluidui.Rect{W: s.width, H: s.height}); err != nil {
		t.Fatal(err)
	}
	s.view, s.ui = &window.View{UI: ui}, ui
	s.infos["a"], s.infos["b"] = desktop.VMInfo{}, desktop.VMInfo{} // nothing to read
	seq := 0
	send = func(b desktop.VMState) {
		seq++
		s.setState(desktop.State{Seq: seq, Loaded: true, VMs: []desktop.VM{
			{Name: "a", State: desktop.VMRunning, Status: "RUNNING"}, {Name: "b", State: b, Status: string(b)},
		}})
		ui.Flush()
	}
	send(desktop.VMRunning)
	if s.at.vm != "a" {
		t.Fatalf("at %v, want a", s.at)
	}
	return s, send
}

func middle(t *testing.T, s *screen, id string) (x, y float64) {
	t.Helper()
	b, ok := s.ui.Bounds(id)
	if !ok || b.W <= 0 || b.H <= 0 {
		t.Fatalf("%s is at %v, %v", id, b, ok)
	}
	return b.X + b.W/2, b.Y + b.H/2
}

func TestClickOutlastsNewState(t *testing.T) {
	s, send := pressScreen(t)
	x, y := middle(t, s, "vm-b")
	s.ui.PointerMove(x, y)
	s.ui.PointerDown(x, y)
	send(desktop.VMStopped) // which also moves the row down, below a title
	s.ui.PointerUp(x, y)
	if s.at.vm != "b" {
		t.Errorf("at %v after a click on b", s.at)
	}
	s.ui.Flush()
	if _, ok := s.ui.Lookup("vm-group-2"); !ok {
		t.Error("the new state is not shown after the click")
	}
}

// A press that is no click must not hold back the window for ever.
func TestStateIsShownAfterPress(t *testing.T) {
	for name, end := range map[string]func(*screen){
		"let go elsewhere": func(s *screen) { s.ui.PointerUp(s.width-1, s.height-1) },
		"cancelled":        func(s *screen) { s.ui.CancelPointer() },
	} {
		s, send := pressScreen(t)
		x, y := middle(t, s, "vm-b")
		s.ui.PointerDown(x, y)
		send(desktop.VMStopped)
		if _, ok := s.ui.Lookup("vm-group-2"); ok {
			t.Errorf("%s: the sidebar was rebuilt during the press", name)
		}
		end(s)
		s.ui.Flush()
		if _, ok := s.ui.Lookup("vm-group-2"); !ok || s.at.vm != "a" {
			t.Errorf("%s: new state shown: %v, at %v", name, ok, s.at)
		}
	}
}

func TestClickRightAfterNewState(t *testing.T) {
	s, send := pressScreen(t)
	send(desktop.VMStopped)
	x, y := middle(t, s, "vm-b")
	s.ui.PointerDown(x, y)
	s.ui.PointerUp(x, y)
	if s.at.vm != "b" {
		t.Errorf("at %v after a click on b", s.at)
	}
}
