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
	log     string
	dark    bool
	compact bool
}

// renderActivity shows the operations, of one VM or of all, beside the log of
// one of them: the newest unless the user picked another.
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
		var b strings.Builder
		for _, l := range s.logs[in.shown] {
			if l.Level == desktop.LevelOutput {
				b.WriteString("  ")
			}
			b.WriteString(l.Text + "\n")
		}
		in.log = strings.TrimSuffix(b.String(), "\n")
	}
	for _, o := range in.ops { // seen here
		if o.Status == desktop.OpFailed && o.ID == in.shown {
			s.dismissed[o.ID] = true
		}
	}
	s.region("page", in, func() el { return s.activity(in) })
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
	list := fluidui.ScrollArea(fluidui.FlexColumn(rows...).ID("ops").Gap(2).Fluid().Padding(space2)).ID("ops-scroll").NoShrink()
	i := slices.IndexFunc(in.ops, func(o desktop.Op) bool { return o.ID == in.shown })
	detail := s.opLog(in.ops[i], in.log)
	if in.compact {
		height := min(190, float64(len(rows))*46+14)
		return fluidui.FlexColumn(list.Fluid().Height(px(height)), rule("ops-rule"), detail).Fill()
	}
	edge := fluidui.FlexColumn().ID("ops-edge").Width(px(1)).Height(fluidui.Percent(100)).NoShrink().Background(fluidui.Paint{Theme: fluidui.ColorBorder})
	return fluidui.FlexRow(list.Width(px(272)).Height(fluidui.Percent(100)), edge, detail.Height(fluidui.Percent(100))).Fill()
}

func (s *screen) opLog(o desktop.Op, lines string) el {
	p := s.palette()
	glyph, ink := opGlyph(p, o)
	mark := icon("log-icon", glyph, 18, ink)
	if o.Status == desktop.OpRunning {
		mark = fluidui.NewSpinner().ID("log-icon").Size(18, 18).NoShrink()
	}
	when := "Started at " + clock(o.Started)
	if o.Ended != 0 {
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
		head = append(head, button("log-retry", "Try again", lucide.RotateCcw, fluidui.Outline, func() {
			s.start("Could not try again", func() (int, error) { return s.svc.Retry(o.ID) })
		}))
	}
	if lines != "" {
		head = append(head, iconButton("log-copy", "Copy the log", lucide.Copy, func() { s.copy(lines) }))
	}
	parts := []el{fluidui.FlexRow(head...).ID("log-head").Align(fluidui.AlignCenter).Gap(space3).Fluid()}
	if o.Progress != nil {
		bar := fluidui.NewProgress(float64(o.Progress.Percent) / 100).ID("log-progress").Fluid().Height(px(6))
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
	body := mono("log-lines", lines)
	if lines == "" {
		body = small("log-lines", "Nothing has been logged.")
	}
	parts = append(parts, fluidui.ScrollArea(
		fluidui.FlexColumn(body).ID("log-body").Fluid().Padding(space3, space3+2),
	).ID("log-scroll").Fluid().Grow(1).Basis(px(0)).MinHeight(px(80)).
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

func took(o desktop.Op) string {
	d := time.Duration(o.Ended-o.Started) * time.Millisecond
	if d < time.Second {
		return "under a second"
	}
	return strings.TrimSuffix(d.Round(time.Second).String(), "m0s")
}
