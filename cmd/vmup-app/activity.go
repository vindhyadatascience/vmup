//go:build !linux || desktop

package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"

	"github.com/vindhyadatascience/vmup/internal/desktop"
)

type activityInputs struct {
	vm      string
	ops     []desktop.Op
	shown   int
	logged  bool // it has a log
	dark    bool
	compact bool
}

// logView is how far the log shown is scrolled. The page that holds it is built
// anew now and then, and the log grows, so the toolkit does not keep it.
type logView struct {
	op     int
	y      float64
	follow bool // it stays at its end as it grows, until the user scrolls up
	moved  bool // it was built anew and is still to be scrolled to y
}

// renderActivity shows the operations, of one VM or of all, beside the log of
// one of them: the newest unless the user picked another. The lines of the log
// are a region of their own, so that a new one leaves the buttons alone.
func (s *screen) renderActivity(vm string) {
	in := activityInputs{vm: vm, dark: s.palette().dark, compact: s.compact()}
	for _, o := range s.state.Ops {
		if vm == "" || o.VM == vm {
			in.ops = append(in.ops, o)
		}
	}
	if len(in.ops) > 0 {
		in.shown = in.ops[0].ID
		if slices.ContainsFunc(in.ops, func(o desktop.Op) bool { return o.ID == s.op[vm] }) {
			in.shown = s.op[vm]
		}
		in.logged = len(s.logs[in.shown]) > 0
	}
	for _, o := range in.ops { // seen here
		if o.Status == desktop.OpFailed && o.ID == in.shown {
			s.dismissed[o.ID] = true
		}
	}
	list, _ := s.ui.ScrollState("ops-scroll")
	s.region("page", in, func() el {
		delete(s.regions, "log-lines") // it goes with the page
		s.log.moved = true
		return s.activity(in)
	})
	if s.log.moved && list.Offset.Y > 0 {
		_ = s.ui.ScrollTo("ops-scroll", 0, list.Offset.Y)
	}
	if len(in.ops) == 0 {
		return
	}
	if s.log.op != in.shown {
		s.log = logView{op: in.shown, follow: true, moved: true}
	}
	running := slices.ContainsFunc(in.ops, func(o desktop.Op) bool { return o.ID == in.shown && o.Status == desktop.OpRunning })
	lines := logInputs{parts: logParts(s.logs[in.shown]), running: running, dark: in.dark}
	moved, built := s.log.moved, false
	s.log.moved = true // without its lines it cannot be scrolled for a moment
	s.region("log-lines", lines, func() el { built = true; return s.logLines(lines) })
	s.log.moved = moved || built
}

type logInputs struct {
	parts   []logPart
	running bool
	dark    bool
}

// logPart is lines of a log that follow each other and look the same.
type logPart struct {
	level desktop.Level
	text  string
}

func logParts(lines []desktop.Line) []logPart {
	var out []logPart
	for _, l := range lines {
		if n := len(out); n > 0 && out[n-1].level == l.Level {
			out[n-1].text += "\n" + l.Text
		} else {
			out = append(out, logPart{l.Level, l.Text})
		}
	}
	return out
}

// logText is a log to be pasted elsewhere: what a tool said is indented.
func logText(lines []desktop.Line) string {
	var b strings.Builder
	for _, l := range lines {
		if l.Level == desktop.LevelOutput {
			b.WriteString("  ")
		}
		b.WriteString(l.Text + "\n")
	}
	return strings.TrimSuffix(b.String(), "\n")
}

func (s *screen) logLines(in logInputs) el {
	if len(in.parts) == 0 {
		say := "Nothing has been logged."
		if in.running {
			say = "Nothing has been logged yet."
		}
		return fluidui.FlexColumn(small("log-none", say)).Fluid()
	}
	var out []el
	for i, part := range in.parts {
		e := mono(fmt.Sprint("log-part-", i), part.text).Fluid().NoShrink()
		switch part.level {
		case desktop.LevelOutput:
			e = e.Muted().Padding(0, 0, 0, space4)
		case desktop.LevelWarning:
			e = e.Color(s.palette().warn)
		}
		out = append(out, e)
	}
	return fluidui.FlexColumn(out...).Fluid()
}

// scrolledLog notes that the log shown was scrolled, by the user or by followLog.
func (s *screen) scrolledLog(at fluidui.ScrollOffset) {
	if s.log.moved {
		return // that is not where it is to be
	}
	if at.Y >= s.logEnd() {
		s.log.follow = true
	} else if at.Y < s.log.y {
		s.log.follow = false
	}
	s.log.y = at.Y
}

// logEnd is about how far the log shown can be scrolled.
func (s *screen) logEnd() float64 {
	const near = 3 // borders, and what is lost in rounding
	view, _ := s.ui.Bounds("log-scroll")
	all, _ := s.ui.Bounds("log-body")
	return max(0, all.H-view.H-near)
}

// followLog keeps the log shown at its end, or where the user has scrolled to.
// It works once the log is laid out, and reports whether it moved it.
func (s *screen) followLog() bool {
	at, err := s.ui.ScrollState("log-scroll")
	if err != nil || s.ui.Viewport.H <= 0 {
		return false
	}
	to := s.log.y
	if s.log.follow {
		if to = s.logEnd() + 10; at.Offset.Y >= s.logEnd() { // there; it may be scrolling
			to = at.Offset.Y
		}
	} else if !s.log.moved {
		return false
	}
	if s.log.moved = false; to == at.Offset.Y {
		s.log.y = to
		return false
	}
	s.log.y = min(s.log.y, to) // so that this does not look like the user going up
	_ = s.ui.ScrollTo("log-scroll", 0, to)
	now, _ := s.ui.ScrollState("log-scroll")
	s.log.y = now.Offset.Y
	return now.Offset != at.Offset
}

// showLog goes to the log of an operation, on its VM's page if it has one.
func (s *screen) showLog(o desktop.Op) {
	if o.VM != "" && s.vm(o.VM) != nil {
		s.op[o.VM] = o.ID
		s.go_(place{pageMachine, o.VM, tabActivity})
		return
	}
	s.op[""] = o.ID
	s.go_(place{page: pageActivity})
}

// retry runs an operation again and shows the log of the new one, in place of
// that of the old one if the user is looking at that.
func (s *screen) retry(o desktop.Op) {
	s.dismissed[o.ID] = true
	s.do("Could not try again", func() error {
		id, err := s.svc.Retry(o.ID)
		if err == nil {
			s.post(func() {
				for vm, shown := range s.op {
					if shown == o.ID {
						s.op[vm] = id
					}
				}
				s.render()
			})
		}
		return err
	})
}

func (s *screen) activity(in activityInputs) el {
	if len(in.ops) == 0 {
		what := "What vmup does shows up here with its log: starting VMs, opening tunnels, copying files."
		return empty("no-ops", lucide.Activity, "Nothing has happened yet", what)
	}
	p := s.palette()
	var rows []el
	for _, o := range in.ops {
		glyph, ink := opGlyph(p, o)
		detail := opDetail(o)
		rows = append(rows, tile(fmt.Sprint("op-", o.ID), o.Title+", "+detail, o.ID == in.shown, func() { s.op[in.vm] = o.ID; s.render() },
			func(r *fluidui.Renderer, b fluidui.Rect, t fluidui.Theme) {
				_ = r.DrawIcon(fluidui.Rect{X: b.X + 8, Y: b.Y + 6, W: 16, H: 16}, glyph, fluidui.IconOptions{Color: ink})
				label(r, fluidui.Rect{X: b.X + 32, Y: b.Y + 5, W: b.W - 40, H: 18}, o.Title, textBody, 500, t.Foreground)
				label(r, fluidui.Rect{X: b.X + 32, Y: b.Y + 23, W: b.W - 40, H: 16}, detail, textSmall, 400, t.MutedForeground)
			}).Height(px(44)).NoShrink().Fluid())
	}
	list := fluidui.ScrollArea(listed(fluidui.FlexColumn(rows...).ID("ops").Gap(2).Fluid().Padding(space2), "Activity")).ID("ops-scroll").NoShrink()
	i := slices.IndexFunc(in.ops, func(o desktop.Op) bool { return o.ID == in.shown })
	detail := s.opLog(in.ops[i], in.logged)
	if in.compact {
		height := min(190, float64(len(rows))*46+14)
		return fluidui.FlexColumn(list.Fluid().Height(px(height)), rule("ops-rule"), detail).Fill()
	}
	edge := fluidui.FlexColumn().ID("ops-edge").Width(px(1)).Height(fluidui.Percent(100)).NoShrink().Background(fluidui.Paint{Theme: fluidui.ColorBorder})
	return fluidui.FlexRow(list.Width(px(272)).Height(fluidui.Percent(100)), edge, detail.Height(fluidui.Percent(100))).Fill()
}

func (s *screen) opLog(o desktop.Op, logged bool) el {
	p := s.palette()
	glyph, ink := opGlyph(p, o)
	mark := icon("log-icon", glyph, 18, ink)
	if o.Status == desktop.OpRunning {
		mark = fluidui.NewSpinner().ID("log-icon").Size(18, 18).NoShrink()
	}
	when := "Started at " + clock(o.Started)
	switch {
	case o.Ended == 0:
	case o.Status == desktop.OpFailed:
		when += ", failed " + after(o)
	case o.Status == desktop.OpCancelled:
		when += ", cancelled " + after(o)
	default:
		when += ", took " + took(o)
	}
	head := []el{mark, fluidui.FlexColumn(
		fluidui.Text(o.Title).ID("log-title").FontSize(textBody).Weight(600).Truncate(),
		small("log-when", when).Truncate(),
	).ID("log-head-text").Grow(1).Basis(px(0)).MinWidth(px(0))}
	switch {
	case o.Status == desktop.OpRunning:
		name := "Cancel"
		if o.Cancelling {
			name = "Cancelling…"
		}
		head = append(head, button("log-cancel", name, 0, fluidui.Outline, func() { s.svc.Cancel(o.ID) }).Disabled(o.Cancelling))
	case o.NeedsLogin != "":
		head = append(head, button("log-login", "Log in", lucide.LogIn, fluidui.Default, func() {
			s.start("Could not log in", func() (int, error) { return s.svc.Login(o.NeedsLogin) })
		}))
	case o.CanRetry:
		head = append(head, button("log-retry", "Try again", lucide.RotateCcw, fluidui.Outline, func() { s.retry(o) }))
	}
	if logged {
		head = append(head, iconButton("log-copy", "Copy the log", lucide.Copy, func() {
			s.copy(logText(s.logs[o.ID]))
			s.toast("Copied", "", fluidui.Default)
		}))
	}
	parts := []el{fluidui.FlexRow(head...).ID("log-head").Align(fluidui.AlignCenter).Gap(space3).Fluid()}
	if o.Progress != nil {
		bar := fluidui.NewProgress(float64(o.Progress.Percent) / 100).ID("log-progress").AccessibleName(o.Title).Fluid().Height(px(6))
		parts = append(parts, fluidui.FlexColumn(
			fluidui.FlexRow(
				text("log-file", o.Progress.File).Truncate().Grow(1).Basis(px(0)).MinWidth(px(0)),
				small("log-percent", fmt.Sprintf("%d%% · %s", o.Progress.Percent, o.Progress.Detail)).NoShrink(),
			).ID("log-progress-text").Gap(space2).Fluid(), bar,
		).ID("log-progress-box").Gap(6).Fluid())
	}
	if o.Message != "" {
		wash, mark := p.badWash, lucide.CircleX
		if o.Status == desktop.OpPartial {
			wash, mark = p.warnWash, lucide.TriangleAlert
		}
		parts = append(parts, s.note("log-message", mark, ink, wash, sentence(o.Message)))
	}
	parts = append(parts, fluidui.ScrollArea(
		fluidui.FlexColumn(
			fluidui.FlexColumn().ID("log-lines").Fluid().NoShrink(),
		).ID("log-body").Fluid().Padding(space3, space3+2),
	).ID("log-scroll").OnScroll(s.scrolledLog).Fluid().Grow(1).Basis(px(0)).MinHeight(px(80)).
		Background(fluidui.Paint{Theme: fluidui.ColorCard}).Border(1, fluidui.Paint{Theme: fluidui.ColorBorder}).Radius(radiusCard))
	return fluidui.FlexColumn(parts...).ID("log").Gap(space3).Grow(1).Basis(px(0)).MinWidth(px(0)).MinHeight(px(0)).Fluid().Padding(space4, space5, space5, space5)
}

// opDetail is when an operation started and how it is or went.
func opDetail(o desktop.Op) string {
	how := "done in " + took(o)
	switch {
	case o.Progress != nil:
		how = fmt.Sprintf("running, %d%%", o.Progress.Percent)
	case o.Status == desktop.OpRunning:
		how = "running"
	case o.Status == desktop.OpFailed:
		how = "failed"
	case o.Status == desktop.OpPartial:
		how = "partly done"
	case o.Status == desktop.OpCancelled:
		how = "cancelled"
	}
	return clock(o.Started) + " · " + how
}

func clock(ms int64) string { return time.UnixMilli(ms).Format("15:04") }

// after is when an operation that did not finish ended.
func after(o desktop.Op) string {
	if o.Ended-o.Started < 1000 {
		return "at once"
	}
	return "after " + took(o)
}

func took(o desktop.Op) string {
	d := time.Duration(o.Ended-o.Started) * time.Millisecond
	if d < time.Second {
		return "under a second"
	}
	return strings.TrimSuffix(d.Round(time.Second).String(), "m0s")
}
