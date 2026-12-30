//go:build !linux || desktop

package main

import (
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/vindhyadatascience/vmup/internal/desktop"
)

// termScreen is a laid out screen without a window that shows terminal 1 on VM a,
// which has written out. sent returns what reached its program since the last call.
func termScreen(t *testing.T, out string) (s *screen, v *termView, sent func() string) {
	t.Helper()
	s, _ = pressScreen(t)
	v = &termView{id: 1}
	var got []string
	v.send = func(text string) { got = append(got, text) }
	v.resize = func(int, int) {}
	if err := s.buildTerminal(v); err != nil {
		t.Fatal(err)
	}
	s.terms[1] = v
	s.state.Terminals = []desktop.Terminal{{ID: 1, VM: "a", Running: true}}
	s.go_(place{pageMachine, "a", "1"})
	s.update()
	if err := s.ui.Layout(s.ui.Viewport); err != nil {
		t.Fatal(err)
	}
	v.write([]byte(out))
	got = nil
	return s, v, func() string {
		all := strings.Join(got, "")
		got = nil
		return all
	}
}

// over is the place in the window of a cell in sight.
func over(v *termView, row, col int) (x, y float64) {
	b, _ := v.ui.Bounds(v.term.Root().ID)
	return b.X + termInset + (float64(col)+0.5)*cellWidth, b.Y + termInset + (float64(row)+0.5)*lineHeight
}

func (v *termView) selection() string {
	var p pocket
	was := v.ui.Clipboard
	defer func() { v.ui.Clipboard = was }()
	v.ui.Clipboard = &p
	v.term.CopySelection()
	return p.text
}

func TestWheel(t *testing.T) {
	const up, down = "\x1b[A", "\x1b[B"
	for _, test := range []struct {
		name, out string
		precise   bool
		dy        []float64
		want      string
	}{
		{"full screen", "\x1b[?1049h", true, []float64{2 * lineHeight}, down + down},
		{"by pixels", "\x1b[?1049h", true, slices.Repeat([]float64{-7}, 6), up + up},
		{"and back", "\x1b[?1049h", true, []float64{-20, 20, 1}, down},
		{"a step of a mouse", "\x1b[?1049h", false, []float64{2}, down},
		{"application keys", "\x1b[?1049h\x1b[?1h", true, []float64{lineHeight}, "\x1bOB"},
		{"no arrows wanted", "\x1b[?1049h\x1b[?1007l", true, []float64{90}, ""},
		{"at the prompt", "", true, []float64{90}, ""},
		{"mouse", "\x1b[?1049h\x1b[?1000h\x1b[?1006h", true, []float64{90}, "\x1b[<65;3;2M"},
		{"mouse, up", "\x1b[?1000h\x1b[?1006h", true, []float64{-90}, "\x1b[<64;3;2M"},
		{"old mouse", "\x1b[?1000h", true, []float64{90}, "\x1b[Ma#\""},
	} {
		s, v, sent := termScreen(t, test.out)
		x, y := over(v, 1, 2)
		for _, dy := range test.dy {
			s.ui.HandleScroll(fluidui.ScrollInput{X: x, Y: y, DeltaY: dy, Precise: test.precise, Phase: fluidui.ScrollDelta})
		}
		if got := sent(); got != test.want {
			t.Errorf("%s: %q, want %q", test.name, got, test.want)
		}
	}
}

func TestWheelScrollsBack(t *testing.T) {
	s, v, sent := termScreen(t, strings.Repeat("x\r\n", 200))
	end := v.term.Root().ScrollY
	x, y := over(v, 1, 2)
	s.ui.HandleScroll(fluidui.ScrollInput{X: x, Y: y, DeltaY: -100, Precise: true, Phase: fluidui.ScrollDelta})
	if at := v.term.Root().ScrollY; at != end-100 || sent() != "" {
		t.Errorf("scrolled from %v to %v", end, at)
	}
	v.write([]byte("more\r\n"))
	if at := v.term.Root().ScrollY; at != end-100 {
		t.Errorf("output scrolled to %v", at)
	}
	v.input("a")
	if at := v.term.Root().ScrollY; at <= end {
		t.Errorf("typing left it at %v of %v", at, end)
	}
}

func TestClicksSelect(t *testing.T) {
	click := func(s *screen, v *termView, n, row, col int, m fluidui.Modifiers) {
		x, y := over(v, row, col)
		for range n {
			s.ui.PointerDownWithModifiers(x, y, m)
			s.ui.PointerUp(x, y)
		}
	}
	const out = "one ~/two/three.txt four\r\n(five)"
	s, v, sent := termScreen(t, out)
	click(s, v, 2, 0, 8, fluidui.Modifiers{})
	if got := v.selection(); got != "~/two/three.txt" {
		t.Errorf("two clicks select %q", got)
	}
	if s.ui.Focused() != "term-1" {
		t.Errorf("focus is at %q", s.ui.Focused())
	}
	click(s, v, 3, 1, 2, fluidui.Modifiers{})
	if got := v.selection(); got != "(five)" {
		t.Errorf("three clicks select %q", got)
	}
	if got := sent(); got != "" {
		t.Errorf("the program heard %q", got)
	}
	v.write([]byte("\x1b[?1049h"))
	if got := v.selection(); got != "" {
		t.Errorf("%q is selected on another screen", got)
	}
	v.write([]byte("\x1b[?1049l"))
	click(s, v, 2, 0, 8, fluidui.Modifiers{})
	s.ui.TextInput("a")
	if got := v.selection(); got != "" || sent() != "a" {
		t.Errorf("%q is selected after typing", got)
	}

	// A program with the mouse gets the clicks, and none that select anyway.
	s, v, sent = termScreen(t, out+"\x1b[?1000h\x1b[?1006h")
	click(s, v, 1, 0, 0, fluidui.Modifiers{})
	if got := sent(); got != "\x1b[<0;1;1M\x1b[<0;1;1m" {
		t.Errorf("a click is %q", got)
	}
	x, y := over(v, 0, 0)
	s.ui.PointerDownWithModifiers(x, y, fluidui.Modifiers{Alt: true, Shift: true})
	s.ui.PointerMove(x+2*cellWidth, y)
	s.ui.PointerUp(x+2*cellWidth, y)
	if got := v.selection(); got != "one" || sent() != "" {
		t.Errorf("a forced drag selects %q", got)
	}
	click(s, v, 1, 0, 4, fluidui.Modifiers{})
	if got := sent(); got == "" {
		t.Error("the program has lost the mouse")
	}
}

func TestFind(t *testing.T) {
	s, v, sent := termScreen(t, "Needle 1\r\n"+strings.Repeat("hay\r\n", 100)+"日本 needle 2\r\nend")
	if !s.shortcut("f", fluidui.Modifiers{Meta: runtime.GOOS == "darwin", Control: runtime.GOOS != "darwin", Shift: runtime.GOOS != "darwin"}) {
		t.Fatal("no bar")
	}
	f := s.finding
	f.text.Set("needle")
	bottom := v.term.Root().ScrollY
	for i, step := range []struct {
		where, row int
		says       string
	}{{findTyped, 101, "2 of 2"}, {findTyped, 101, "2 of 2"}, {findUp, 0, "1 of 2"}, {findUp, 101, "2 of 2"}, {findDown, 0, "1 of 2"}} {
		s.findNext(f, step.where)
		if f.at.row != step.row || f.says.Get() != step.says || !strings.EqualFold(v.selection(), "needle") {
			t.Errorf("step %d: at %v, %s, selected %q", i, f.at, f.says.Get(), v.selection())
		}
	}
	if at := v.term.Root().ScrollY; at != 0 || bottom == 0 {
		t.Errorf("scrolled to %v, from %v", at, bottom)
	}
	if s.ui.Focused() != "find-text" || sent() != "" {
		t.Errorf("focus went to %q", s.ui.Focused())
	}
	f.text.Set("nail")
	s.findNext(f, findTyped)
	if f.says.Get() != "Not found" || v.selection() != "" {
		t.Errorf("%s, selected %q", f.says.Get(), v.selection())
	}
	s.ui.KeyDown(fluidui.KeyEscape, false)
	s.ui.Flush()
	if s.finding != nil || s.ui.Focused() != "term-1" {
		t.Errorf("Escape leaves the focus at %q", s.ui.Focused())
	}
}

func TestLinksInText(t *testing.T) {
	text := readText([]string{
		"see https://example.com/a_(b), ", // ends with a space, so it is not full
		"(http://example.org/x). at https:", "//example.net/long   ", ""})
	for _, test := range []struct {
		at   cell
		want string
	}{
		{cell{0, 4}, "https://example.com/a_(b)"}, {cell{0, 28}, "https://example.com/a_(b)"}, {cell{0, 29}, ""}, {cell{0, 1}, ""},
		{cell{1, 0}, ""}, {cell{1, 5}, "http://example.org/x"}, {cell{1, 22}, ""},
		{cell{1, 28}, "https://example.net/long"}, {cell{2, 3}, "https://example.net/long"}, {cell{2, 19}, ""}, {cell{9, 9}, ""},
	} {
		if got := text.link(test.at); got != test.want {
			t.Errorf("%v: %q, want %q", test.at, got, test.want)
		}
	}
	wide := readText([]string{"日本 é "})
	if from, to := wide.word(cell{0, 3}); string(wide.chars[from:to]) != "日本" {
		t.Errorf("the second half of a wide character is in %q", string(wide.chars[from:to]))
	}
}

// Every box has to reach the edges of its row, with its lines where those of its
// neighbours are.
func TestBoxesFillTheRow(t *testing.T) {
	const middle = 15 - boxMiddle/1000*fontSize // in the row, whose text stands on 15
	for r := rune(0x2500); r <= 0x259f; r++ {
		top, bottom, ok := boxInk(r)
		if !ok {
			continue
		}
		tr, _, _ := boxes{}.TextUnitStyle("a"+string(r), 1)
		ink := fluidui.Rect{Y: 15 - top/1000*fontSize, W: cellWidth, H: (top - bottom) / 1000 * fontSize}
		_, y0 := tr.Point(ink, 0, ink.Y)
		_, y1 := tr.Point(ink, 0, ink.Y+ink.H)
		if top == boxTop && (y0 > 0 || y0 < -0.5) || bottom == boxBottom && (y1 < lineHeight || y1 > lineHeight+0.5) {
			t.Errorf("%c reaches from %.2f to %.2f", r, y0, y1)
		}
		if _, y := tr.Point(ink, 0, middle); y < middle-0.01 || y > middle+0.01 {
			t.Errorf("the middle of %c moves from %.2f to %.2f", r, middle, y)
		}
	}
	for _, text := range []string{"a", "é", "–", "日", "→"} {
		if _, _, ok := (boxes{}).TextUnitStyle(text, 0); ok {
			t.Errorf("%s is changed", text)
		}
	}
}
