//go:build !linux || desktop

package main

import (
	"fmt"
	"slices"
	"unicode"

	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
)

// finder is the bar that finds text in a terminal.
type finder struct {
	term int
	text *fluidui.Property[string]
	says *fluidui.Property[string] // which match is shown, of how many
	at   cell                      // where that is
	any  bool                      // there is one
}

// openFind opens the bar for the terminal with the focus, or the one in sight.
func (s *screen) openFind() bool {
	id := s.term()
	for _, shown := range s.shown() {
		if s.ui.Focused() == fmt.Sprint("term-", shown) {
			id = shown
		}
	}
	if s.terms[id] == nil {
		return false
	}
	if s.finding == nil || s.finding.term != id {
		text := ""
		if s.finding != nil {
			text = s.finding.text.Get()
		}
		s.finding = &finder{term: id, text: fluidui.NewProperty(text), says: fluidui.NewProperty("")}
	}
	s.render()
	s.ui.FocusWidget("find-text")
	_ = s.ui.SetSelection("find-text", 0, len(s.finding.text.Get()))
	return true
}

func (s *screen) closeFind() {
	if f := s.finding; f != nil {
		s.finding = nil
		s.render()
		s.focusTerminal(f.term)
	}
}

func (s *screen) renderFind() {
	if s.finding != nil && !slices.Contains(s.shown(), s.finding.term) {
		s.finding = nil
	}
	s.show("find", s.finding != nil)
	s.region("find", s.finding, func() el {
		f := s.finding
		if f == nil {
			return fluidui.FlexRow()
		}
		input := fluidui.Input().ID("find-text").AccessibleName("Find in the terminal").Placeholder("Find").BindValue(f.text).
			OnChange(func(string) { s.post(func() { s.findNext(f, findTyped) }) }).Width(px(190)).Height(px(28))
		input.Widget.OnKey = func(key fluidui.Key, mods fluidui.Modifiers) bool {
			switch {
			case key == fluidui.KeyEscape:
				s.post(s.closeFind)
			case key == fluidui.KeyEnter && mods.Shift:
				s.findNext(f, findDown)
			case key == fluidui.KeyEnter:
				s.findNext(f, findUp)
			default:
				return s.shortcut(key, mods)
			}
			return true
		}
		return fluidui.FlexRow(input,
			small("find-says", "").BindText(f.says).Width(px(76)).NoShrink().TextAlign(fluidui.TextAlignCenter),
			iconButton("find-up", "Previous match (Enter)", lucide.ChevronUp, func() { s.findNext(f, findUp) }),
			iconButton("find-down", "Next match (Shift+Enter)", lucide.ChevronDown, func() { s.findNext(f, findDown) }),
			iconButton("find-close", "Close (Escape)", lucide.X, func() { s.post(s.closeFind) }),
		).Align(fluidui.AlignCenter).Gap(2).Padding(space1).
			Background(fluidui.Paint{Theme: fluidui.ColorPopover}).Border(1, fluidui.Paint{Theme: fluidui.ColorBorder}).Radius(radiusCard)
	})
}

// Where to look for the next match: from the newest output up, as most often what is
// looked for has just gone by.
const (
	findTyped = iota // up, and the match shown is still good
	findUp
	findDown
)

// findNext selects another match, and scrolls to it.
func (s *screen) findNext(f *finder, where int) {
	v := s.terms[f.term]
	if v == nil || s.finding != f {
		return
	}
	want := []rune(f.text.Get())
	if len(want) == 0 {
		f.any = false
		f.says.Set("")
		v.unselect()
		return
	}
	t := v.text()
	found := t.find(want)
	if len(found) == 0 {
		f.any = false
		f.says.Set("Not found")
		s.say(false, "Not found")
		return
	}
	i := nextMatch(t, found, f.at, f.any, where)
	f.at, f.any = t.at[found[i]], true
	f.says.Set(fmt.Sprintf("%d of %d", i+1, len(found)))
	s.say(false, f.says.Get())
	v.selectText(t, found[i], found[i]+len(want))
	root := v.term.Root()
	if y := float64(f.at.row) * lineHeight; !v.modes.FullScreen() && (y < root.ScrollY || y+lineHeight+termInset > root.ScrollY+root.Bounds.H) {
		_ = s.ui.ScrollTo(root.ID, 0, max(0, y-root.Bounds.H/2))
	}
}

// nextMatch is which of the matches found, one at least, comes after the one at at,
// around the end.
func nextMatch(t termText, found []int, at cell, any bool, where int) int {
	last := len(found) - 1
	if !any {
		return last
	}
	if where == findDown {
		for i, start := range found {
			if at.before(t.at[start]) {
				return i
			}
		}
		return 0
	}
	for i := last; i >= 0; i-- {
		if here := t.at[found[i]]; here.before(at) || where == findTyped && here == at {
			return i
		}
	}
	return last
}

// find returns where the text is, whatever its case.
func (t termText) find(want []rune) []int {
	var out []int
	for i := 0; i+len(want) <= len(t.chars); i++ {
		n := 0
		for n < len(want) && unicode.ToLower(t.chars[i+n]) == unicode.ToLower(want[n]) {
			n++
		}
		if n == len(want) {
			out = append(out, i)
			i += n - 1
		}
	}
	return out
}
