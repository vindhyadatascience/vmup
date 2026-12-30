//go:build !linux || desktop

package main

import (
	"math"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
)

// The toolkit's terminal (Wails v3.2.0) tells screen readers nothing of what it
// shows, and takes no part in the input methods for Chinese, Japanese and Korean.
// Both are added here.

// readEvery is how long after output a terminal's text is read again. It is read
// by selecting it, so not for every piece of output.
const readEvery = 300 * time.Millisecond

// shownText is what a screen reader gets of a terminal: the rows in sight.
type shownText struct {
	snapshot fluidui.AccessibilityTextSnapshot
	stale    bool // there was output since, or it was scrolled
	due      bool // it will be read again
	top      int  // the row it began with when last looked at
}

func (v *termView) AccessibilityText() fluidui.AccessibilityTextSnapshot { return v.shown.snapshot }

// PerformAccessibilityTextRequest refuses to select or to change the text: that is
// the program's.
func (v *termView) PerformAccessibilityTextRequest(fluidui.AccessibilityRequest) bool { return false }

// describe gives a terminal its name and its text.
func (v *termView) describe(name string) {
	root := v.term.Root()
	if a := root.Accessibility; a != nil && a.Label != nil && *a.Label == name {
		return
	}
	root.Accessibility = &fluidui.AccessibilityOptions{Role: fluidui.AccessibilityTextArea, Label: &name, TextSource: v}
}

// changed notes that the terminal shows something else.
func (v *termView) changed() {
	v.shown.stale, v.cursorOld = true, true
}

// readShown has the text of the terminals in sight read again some time after they
// have changed.
func (s *screen) readShown() {
	for _, v := range s.terms {
		root := v.term.Root()
		if top := v.topRow(); top != v.shown.top {
			v.shown.top, v.shown.stale = top, true
		}
		if !v.shown.stale || v.shown.due || root.Hidden || root.Bounds.H <= 0 {
			continue
		}
		v.shown.due = true
		time.AfterFunc(readEvery, func() {
			s.post(func() {
				v.shown.due = false
				if s.terms[v.id] == v {
					v.read()
				}
			})
		})
	}
}

func (v *termView) topRow() int { return max(0, int(math.Round(v.term.Root().ScrollY/lineHeight))) }

// read takes the text in sight for screen readers. It has to select it, so it
// leaves the text as it is while the user selects some, or has.
func (v *termView) read() bool {
	v.shown.stale = false // if it cannot be read now, it can after the next change
	if v.rows <= 0 || v.cols <= 0 || v.pressed || !v.modes.Between() || v.selected() != "" {
		return false
	}
	at, ok := v.cursorCell()
	if !ok {
		return false
	}
	top := v.topRow()
	text := v.copyRows(top, top+v.rows-1)
	v.unselect()
	rows := strings.Split(text, "\n")
	for i := range rows {
		rows[i] = strings.TrimRight(rows[i], " ")
	}
	last := len(rows)
	for last > 1 && rows[last-1] == "" && top+last-1 > at.row { // nothing was written there yet
		last--
	}
	rows = rows[:last]
	snap := fluidui.AccessibilityTextSnapshot{ReadOnly: true, Multiline: true}
	root := v.term.Root()
	box, _ := v.ui.Bounds(root.ID)
	start := 0
	for i, row := range rows {
		n := utf8.RuneCountInString(row)
		if top+i == at.row {
			snap.Caret = start + min(n, runesBefore(row, at.col))
		}
		end := start + n
		if i < len(rows)-1 {
			end++ // its newline
		}
		if end > start {
			snap.Boxes = append(snap.Boxes, fluidui.AccessibilityTextBox{Start: start, End: end, Bounds: fluidui.Rect{
				X: box.X + termInset, Y: box.Y + termInset + float64(top+i)*lineHeight - root.ScrollY, W: float64(v.cols) * cellWidth, H: lineHeight}})
		}
		start = end
	}
	if at.row > top+len(rows)-1 {
		snap.Caret = start
	}
	snap.Anchor = snap.Caret
	snap.Value = strings.Join(rows, "\n")
	v.shown.snapshot = snap
	return true
}

// runesBefore is how many characters of a row are before a column.
func runesBefore(row string, col int) int {
	n, at := 0, 0
	for _, r := range row {
		if at += ansi.StringWidth(string(r)); at > col {
			break
		}
		n++
	}
	return n
}

// selected is the text the user has selected.
func (v *termView) selected() string {
	var p pocket
	clipboard := v.ui.Clipboard
	v.ui.Clipboard = &p
	v.term.CopySelection()
	v.ui.Clipboard = clipboard
	return p.text
}

var cursorReply = regexp.MustCompile(`(\d+);(\d+)R$`)

// cursorCell is where the program's cursor is. The toolkit tells only a program
// that asks, so this asks like one and keeps the answer to itself.
func (v *termView) cursorCell() (cell, bool) {
	if v.cursorOld && v.modes.Between() {
		var reply string
		v.asked = &reply
		_, _ = v.term.Write([]byte("\x1b[6n"))
		v.asked = nil
		if m := cursorReply.FindStringSubmatch(reply); m != nil {
			row, _ := strconv.Atoi(m[1])
			col, _ := strconv.Atoi(m[2])
			v.cursor, v.cursorOld, v.cursorKnown = cell{row - 1, col - 1}, false, true
		}
	}
	at := v.cursor
	at.row += max(0, int(math.Round((v.term.Root().ContentHeight-2*termInset)/lineHeight))-v.rows)
	return at, v.cursorKnown
}

// caret is the place of the cursor in the window, which is where an input method
// shows its candidates.
func (v *termView) caret() (fluidui.Rect, bool) {
	at, ok := v.cursorCell()
	box, laid := v.ui.Bounds(v.term.Root().ID)
	if !ok || !laid {
		return fluidui.Rect{}, false
	}
	x := box.X + termInset + float64(at.col)*cellWidth
	y := box.Y + termInset + float64(at.row)*lineHeight - v.term.Root().ScrollY
	return fluidui.Rect{X: min(x, box.X+box.W-1), Y: min(max(y, box.Y), box.Y+box.H-lineHeight), W: 1, H: lineHeight}, true
}

// composition is one use of an input method in a terminal. What is being composed
// is drawn over the terminal and reaches the program only once it is committed.
// Without this, the Enter and the arrows that choose a candidate would reach it.
type composition struct {
	v     *termView
	value fluidui.TextComposition
	ended bool
}

func (v *termView) BeginComposition() fluidui.TextCompositionSession {
	if v.composing != nil {
		v.composing.Cancel()
	}
	v.composing = &composition{v: v}
	return v.composing
}

func (c *composition) Valid() bool { return !c.ended && c.v.composing == c }

func (c *composition) Context() (fluidui.TextInputContext, bool) {
	if !c.Valid() {
		return fluidui.TextInputContext{}, false
	}
	at, ok := c.v.caret()
	if !ok { // some place in the terminal is better than none
		at, _ = c.v.ui.Bounds(c.v.term.Root().ID)
		at.W, at.H = 1, lineHeight
	}
	return fluidui.TextInputContext{CaretBounds: at}, true
}

func (c *composition) Update(value fluidui.TextComposition) bool {
	if !c.Valid() || !utf8.ValidString(value.Text) || value == c.value {
		return false
	}
	c.value = value
	if value.Text != "" {
		c.v.alt = time.Time{} // it belonged to a dead key
		_ = c.v.term.SetFollowOutput(true)
	}
	return true
}

// Commit is also how the host passes on ordinary typing, so it goes the way of that.
func (c *composition) Commit(value fluidui.TextInputCommit) bool {
	if !c.Valid() || !utf8.ValidString(value.Text) {
		return false
	}
	c.Cancel()
	mods := fluidui.Modifiers{Alt: time.Since(c.v.alt) < altLasts}
	c.v.alt = time.Time{}
	c.v.ui.TextInputWithModifiers(value.Text, mods)
	return true
}

func (c *composition) Cancel() {
	c.ended = true
	if c.v.composing == c {
		c.v.composing = nil
	}
}

// altLasts is how long after a key with Alt the text of it can come. The host tells
// of the key first, and of the text without saying that Alt was held.
const altLasts = 250 * time.Millisecond

// noteAlt remembers that the text that comes next was typed with Alt, which
// programs get as an escape before it. On a Mac, Option is instead how many keyboards
// type characters such as @ and |, so its text goes as it is.
func (v *termView) noteAlt(key fluidui.Key, mods fluidui.Modifiers) {
	v.alt = time.Time{}
	if runtime.GOOS != "darwin" && mods.Alt && !mods.Control && !mods.Meta && utf8.RuneCountInString(string(key)) == 1 {
		v.alt = time.Now()
	}
}

// drawComposition draws what is being composed at the cursor, underlined.
func (v *termView) drawComposition(r *fluidui.Renderer) {
	c := v.composing
	if c == nil || c.value.Text == "" {
		return
	}
	at, ok := v.caret()
	if !ok {
		return
	}
	theme := lightPalette.terminal()
	if v.dark != nil && *v.dark {
		theme = darkPalette.terminal()
	}
	box, _ := v.ui.Bounds(v.term.Root().ID)
	props := fluidui.TextProps{Size: fontSize}
	width := func(t string) float64 { return float64(ansi.StringWidth(t)) * cellWidth }
	runes := []rune(c.value.Text)
	w := width(c.value.Text)
	at.X = max(box.X+termInset, min(at.X, box.X+box.W-termInset-w)) // all of it in sight
	r.Clip(box, 0, func() {
		r.Fill(fluidui.Rect{X: at.X, Y: at.Y, W: w, H: at.H}, 0, theme.Background)
		x := at.X
		for _, char := range runes { // each in its cells, as the terminal does
			cw := width(string(char))
			r.DrawIconLabel(fluidui.Rect{X: x, Y: at.Y, W: cw + cellWidth, H: at.H}, string(char), fluidui.IconSlots{}, props, theme.Foreground)
			x += cw
		}
		r.Fill(fluidui.Rect{X: at.X, Y: at.Y + at.H - 2, W: w, H: 1}, 0, theme.Foreground)
		from, to := min(max(c.value.SelectionStart, 0), len(runes)), min(max(c.value.SelectionEnd, 0), len(runes))
		if from < to { // the part that is being converted
			r.Fill(fluidui.Rect{X: at.X + width(string(runes[:from])), Y: at.Y + at.H - 3, W: width(string(runes[from:to])), H: 2}, 0, theme.Foreground)
		} else {
			r.Fill(fluidui.Rect{X: at.X + width(string(runes[:to])), Y: at.Y + 2, W: 1, H: at.H - 4}, 0, theme.Cursor)
		}
	})
}
