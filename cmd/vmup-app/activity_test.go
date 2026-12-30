//go:build !linux || desktop

package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/vindhyadatascience/vmup/internal/desktop"
	"github.com/vindhyadatascience/vmup/internal/fakecloud"
)

// opScreen is pressScreen with these operations, the newest first. None may have
// Ended set: the screen would read about the VMs again, and there is no app.
func opScreen(t *testing.T, ops ...desktop.Op) (s *screen, set func(ops ...desktop.Op)) {
	t.Helper()
	s, _ = pressScreen(t)
	set = func(ops ...desktop.Op) {
		st := s.state
		st.Seq++
		st.Ops = ops
		s.setState(st)
		s.ui.Flush()
	}
	set(ops...)
	return s, set
}

// say adds n lines to the log of an operation.
func say(s *screen, op, n int) {
	var lines []desktop.Line
	for range n {
		lines = append(lines, desktop.Line{Op: op, Index: len(s.logs[op]) + len(lines), Text: fmt.Sprint("line ", len(lines)), Level: desktop.LevelStep})
	}
	s.addLines(lines)
	s.ui.Flush()
}

func toasts(s *screen) string {
	var titles []string
	for _, t := range s.toasts.State() {
		titles = append(titles, t.Title)
	}
	return strings.Join(titles, ", ")
}

func TestLogParts(t *testing.T) {
	lines := []desktop.Line{{Text: "a", Level: desktop.LevelStep}, {Text: "b", Level: desktop.LevelOutput}, {Text: "c", Level: desktop.LevelOutput},
		{Text: "Warning: d", Level: desktop.LevelWarning}}
	want := []logPart{{desktop.LevelStep, "a"}, {desktop.LevelOutput, "b\nc"}, {desktop.LevelWarning, "Warning: d"}}
	if got := logParts(lines); !slices.Equal(got, want) {
		t.Errorf("parts %q, want %q", got, want)
	}
	if got, want := logText(lines), "a\n  b\n  c\nWarning: d"; got != want {
		t.Errorf("text %q, want %q", got, want)
	}
}

func TestLogFollowsItsEnd(t *testing.T) {
	op := desktop.Op{ID: 1, VM: "a", Title: "Start a", Status: desktop.OpRunning, Started: 1}
	s, set := opScreen(t, op)
	s.ui.MeasureWidget = func(w *fluidui.Widget) (float64, float64) { // there is no renderer to do it
		if w.Kind != fluidui.TextKind {
			return 20, 20
		}
		return 20, 18 // of a line
	}
	s.go_(place{pageMachine, "a", tabActivity})
	at := func() float64 {
		s.update()
		st, err := s.ui.ScrollState("log-scroll")
		if err != nil {
			t.Fatal(err)
		}
		return st.Offset.Y
	}
	say(s, 1, 100)
	first := at()
	if first <= 0 {
		t.Fatalf("at %v after 100 lines", first)
	}
	cancel, _ := s.ui.Lookup("log-cancel")
	say(s, 1, 100)
	second := at()
	if second <= first {
		t.Errorf("at %v after 200 lines, was at %v", second, first)
	}
	if now, _ := s.ui.Lookup("log-cancel"); now != cancel {
		t.Error("a new line replaced the Cancel button")
	}
	_ = s.ui.ScrollTo("log-scroll", 0, 50) // the user goes up
	say(s, 1, 100)
	op.Progress = &desktop.Progress{Percent: 5, File: "x"} // which builds the page anew
	set(op)
	if got := at(); got != 50 {
		t.Errorf("at %v after the user scrolled to 50", got)
	}
	_ = s.ui.ScrollTo("log-scroll", 0, 1e6) // and back to the end
	third := at()
	say(s, 1, 100)
	if got := at(); got <= third || third <= second {
		t.Errorf("at %v, then %v, after going back to the end", third, got)
	}
}

func TestToastsOfOperations(t *testing.T) {
	start := desktop.Op{ID: 1, VM: "b", Title: "Start b", Status: desktop.OpRunning, Started: 1}
	copying := desktop.Op{ID: 2, VM: "a", Title: "Copy x to a", Status: desktop.OpRunning, Started: 1, Copies: true}
	s, set := opScreen(t, copying, start) // at a
	failed := start
	failed.Status, failed.Message = desktop.OpFailed, "no quota"
	set(copying, failed)
	if got := toasts(s); got != "Start b failed" {
		t.Fatalf("after a failure elsewhere: %q", got)
	}
	again := start
	again.ID = 3
	set(again, copying, failed)
	if got := toasts(s); got != "" {
		t.Errorf("while it is tried again: %q", got)
	}
	failed3 := failed
	failed3.ID = 3
	set(failed3, copying, failed)
	id := opToast(3)
	press(t, s, id+"::action")
	if want := (place{pageMachine, "b", tabActivity}); s.at != want || s.op["b"] != 3 || toasts(s) != "" {
		t.Errorf("Show log went to %v, operation %d, with toasts %q", s.at, s.op["b"], toasts(s))
	}
	s.go_(place{pageMachine, "a", tabOverview})
	copied := copying
	copied.Status = desktop.OpDone
	set(failed3, copied, failed)
	if got := toasts(s); got != "Copied x to a" {
		t.Errorf("after a copy, away from Files: %q", got)
	}
}

func TestFailuresLeaveRoomForToasts(t *testing.T) {
	s, _ := opScreen(t)
	for _, title := range []string{"one", "two", "two", "three"} {
		s.toast(title, "", fluidui.Destructive)
	}
	s.toast("fine", "", fluidui.Default)
	if got := toasts(s); got != "two, three, fine" {
		t.Errorf("toasts %q", got)
	}
	for _, st := range s.toasts.State() {
		if !st.Visible {
			t.Errorf("%s is not shown", st.Title)
		}
	}
}

func TestLogsAreForgotten(t *testing.T) {
	op := func(id int) desktop.Op { return desktop.Op{ID: id, Title: fmt.Sprint(id), Status: desktop.OpDone} }
	s, set := opScreen(t, op(2), op(1))
	say(s, 1, 1)
	say(s, 2, 1)
	say(s, 4, 1) // its operation comes with the next state
	set(op(3), op(2))
	if len(s.logs[1]) != 0 || len(s.logs[2]) != 1 || len(s.logs[4]) != 1 {
		t.Errorf("logs %v", s.logs)
	}
}

func TestTunnelWork(t *testing.T) {
	for _, test := range []struct {
		title string
		up    bool
		want  string
	}{
		{"", false, ""},
		{"Open tunnels to a", false, "Opening…"},
		{"Open tunnels to a", true, ""},
		{"Open tunnel 80 to a", false, "Opening…"},
		{"Open tunnel 8080 to a", false, ""},
		{"Close tunnel 80 to a", true, "Closing…"},
		{"Close tunnels to a", false, ""},
		{"Start a", false, ""},
	} {
		if got := tunnelWork(test.title, desktop.Port{Local: "80", Up: test.up}); got != test.want {
			t.Errorf("%q, up %v: %q, want %q", test.title, test.up, got, test.want)
		}
	}
}

func TestRetryShowsTheNewLog(t *testing.T) {
	s := diskScreen(t)
	s.start("", func() (int, error) { return s.svc.StartVM("fail-to-start") })
	until(t, s, "the failure", func() bool { return strings.Contains(toasts(s), "Start fail-to-start failed") })
	old := s.state.Ops[0]
	s.showLog(old)
	press(t, s, "log-retry")
	until(t, s, "the second failure", func() bool { return len(s.state.Ops) == 2 && s.state.Ops[0].Status == desktop.OpFailed })
	until(t, s, "the new log", func() bool { return s.log.op == s.state.Ops[0].ID })
	if got := toasts(s); got != "" {
		t.Errorf("toasts %q beside the log", got)
	}
}

func TestTunnelsOpenAndClose(t *testing.T) {
	opened := make(chan string, 1)
	s := cloudScreen(t, func(c *fakecloud.Cloud) { c.Opened = func(url string) { opened <- url } })
	s.go_(place{pageMachine, "analysis", tabOverview})
	port := func(up bool) string {
		for _, p := range s.vm("analysis").Ports {
			if p.Up == up {
				return "port-" + p.Local + "-" + p.Remote
			}
		}
		return ""
	}
	closed := port(false)
	press(t, s, closed+"-open")
	until(t, s, "the tunnel", func() bool { return port(false) == "" && s.has(closed+"-browse") && s.has("tunnels-close") })
	press(t, s, closed+"-browse")
	until(t, s, "the browser", func() bool { return len(opened) == 1 }) // it needs the tunnel, so before that is closed
	press(t, s, "tunnels-close")
	until(t, s, "no tunnels", func() bool { return port(true) == "" && s.has("tunnels-open") && !s.has(closed+"-browse") })
	if got := toasts(s); got != "" {
		t.Errorf("toasts %q", got)
	}
}
