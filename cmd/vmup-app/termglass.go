//go:build !linux || desktop

package main

import (
	"fmt"
	"math"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/charmbracelet/x/ansi"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
)

// What the toolkit's terminal (Wails v3.2.0) lacks is added from outside, with
// what it offers the public: a sheet of glass over it takes the pointer and the
// wheel, and an effect on its text closes the gaps in lines.

// The toolkit's measures of a terminal, in logical pixels.
const (
	cellWidth  = fontSize * 0.6
	lineHeight = 21.0 // fontSize*1.55, rounded up
	termInset  = 8.0
)

// mouseModes are the private modes with which a program asks for the mouse.
var mouseModes = []int{9, 1000, 1002, 1003}

// glass lies exactly over a terminal.
type glass struct {
	s *screen
	v *termView
}

func (s *screen) glass(v *termView) el {
	text := fluidui.CursorText
	e := fluidui.NewCustomElement(&glass{s, v}, fluidui.CustomElementOptions{KeepWheelAxis: true}).ID(fmt.Sprintf("term-%d-glass", v.id)).
		Absolute(px(-ringInset), px(-ringInset), px(-ringInset), px(-ringInset))
	e.Widget.CursorOverride = &text
	return e
}

func (*glass) Measure(fluidui.ElementConstraints) fluidui.ElementSize { return fluidui.ElementSize{} }
func (*glass) Layout(fluidui.ElementSize)                             {}
func (g *glass) Paint(r *fluidui.Renderer, _ fluidui.CustomPaintContext) {
	g.v.drawComposition(r)
}

func (g *glass) HandleEvent(_ fluidui.CustomElementContext, e fluidui.CustomElementEvent) bool {
	switch e.Kind {
	case fluidui.CustomPointer:
		e.Pointer.Modifiers = e.Modifiers
		g.s.pointAt(g.v, e.Pointer)
		return true
	case fluidui.CustomWheel:
		return g.v.wheel(e)
	}
	return false
}

// wheel passes the wheel on to a program that has the whole screen: as what the
// mouse did if it asked for that, and else as arrow keys, which less and vim
// understand. False leaves it to the toolkit, which scrolls back.
func (v *termView) wheel(e fluidui.CustomElementEvent) bool {
	mouse := v.usesMouse()
	if keys, set := v.modes.On(1007); !mouse && (!v.modes.FullScreen() || set && !keys) {
		v.wheelX, v.wheelY = 0, 0
		return false
	}
	x, y := steps(&v.wheelX, e.DeltaX, cellWidth, e.Precise), steps(&v.wheelY, e.DeltaY, lineHeight, e.Precise)
	v.still = true
	defer func() { v.still = false }()
	if !mouse {
		key := fluidui.KeyDown
		if y < 0 {
			key = fluidui.KeyUp
		}
		for range max(y, -y) {
			v.key(key, fluidui.Modifiers{})
		}
		return true
	}
	// One report for each event: programs scroll by several lines for it.
	for _, r := range []struct {
		by, less, more int
	}{{y, 64, 65}, {x, 66, 67}} {
		switch {
		case r.by < 0:
			v.input(v.mouseReport(r.less, e.Pointer.X, e.Pointer.Y))
		case r.by > 0:
			v.input(v.mouseReport(r.more, e.Pointer.X, e.Pointer.Y))
		}
	}
	return true
}

// steps adds what the wheel has moved to sum, and takes the whole lines or columns
// out of it. A touchpad moves by single pixels. A step of a mouse is three lines
// or so, and never none.
func steps(sum *float64, by, size float64, precise bool) int {
	if by == 0 {
		return 0
	}
	if *sum*by < 0 {
		*sum = 0 // the other way now
	}
	if !precise {
		by *= 1.5
	}
	*sum += by
	n := math.Trunc(*sum / size)
	*sum -= n * size
	if n == 0 && !precise {
		n, *sum = math.Copysign(1, by), 0
	}
	return int(n)
}

func (v *termView) usesMouse() bool {
	return slices.ContainsFunc(mouseModes[1:], func(n int) bool { on, _ := v.modes.On(n); return on })
}

// mouseReport is what the program is told of a button, in the encoding it asked for.
func (v *termView) mouseReport(button int, x, y float64) string {
	on := func(n int) bool { yes, _ := v.modes.On(n); return yes }
	col := min(max(int((x-termInset)/cellWidth)+1, 1), max(v.cols, 1))
	row := min(max(int((y-termInset)/lineHeight)+1, 1), max(v.rows, 1))
	switch {
	case on(1016):
		return fmt.Sprintf("\x1b[<%d;%d;%dM", button, int(x), int(y))
	case on(1006):
		return fmt.Sprintf("\x1b[<%d;%d;%dM", button, col, row)
	case on(1015):
		return fmt.Sprintf("\x1b[%d;%d;%dM", button+32, col, row)
	case on(1005):
		return "\x1b[M" + string([]rune{rune(button + 32), rune(col + 32), rune(row + 32)})
	}
	return "\x1b[M" + string([]byte{byte(button + 32), byte(min(col+32, 255)), byte(min(row+32, 255))})
}

// clicks counts the clicks that make a double or triple one.
type clicks struct {
	n      int
	at     cell
	last   time.Time
	picked bool // this press has selected something, or opened a link: a drag does not count
	force  bool // this press selects although the program has the mouse
}

const doubleClick = 400 * time.Millisecond

// pointAt handles the pointer over a terminal: a second click selects a word, a
// third one a line, and one with the command key opens the link there. The rest is
// for the toolkit, which selects text or tells the program. With Option (Shift
// where there is none) the user selects text whatever the program wants.
func (s *screen) pointAt(v *termView, e fluidui.PointerEvent) {
	c := &v.clicks
	switch e.Phase {
	case fluidui.PointerPress:
		v.pressed = true
	case fluidui.PointerRelease, fluidui.PointerCancel:
		v.pressed = false
		v.shown.stale = true // it was not read during a selection
	}
	if e.Phase == fluidui.PointerPress {
		at := v.cellAt(e.X, e.Y)
		c.force, c.picked = false, false
		if v.usesMouse() {
			c.force = e.Modifiers.Alt
			if runtime.GOOS != "darwin" {
				c.force = e.Modifiers.Shift
			}
		}
		if at == c.at && time.Since(c.last) < doubleClick {
			c.n++
		} else {
			c.n = 1
		}
		c.at, c.last = at, time.Now()
		follow := e.Modifiers.Meta
		if runtime.GOOS != "darwin" {
			follow = e.Modifiers.Control
		}
		if follow || c.n > 1 && (c.force || !v.usesMouse()) {
			t := v.text()
			if link := t.link(at); follow && link != "" {
				c.picked = true
				_ = s.ui.Focus(v.term.Root().ID)
				s.do("Could not open the link", func() error { return s.svc.OpenLink(link) })
				return
			}
			if !follow {
				from, to := t.word(at)
				if c.n > 2 {
					from, to = t.line(at)
				}
				if from < to {
					c.picked = true
					_ = s.ui.Focus(v.term.Root().ID)
					v.selectText(t, from, to)
					return
				}
			}
		}
	}
	if c.picked || v.press == nil {
		return
	}
	v.still = true
	defer func() { v.still = false }()
	if c.force && v.ownMouse(func() { v.press(e) }) {
		return
	}
	v.press(e)
}

// cell is a place in a terminal. Rows count from the oldest line there is.
type cell struct{ row, col int }

func (c cell) before(d cell) bool { return c.row < d.row || c.row == d.row && c.col < d.col }

func (v *termView) cellAt(x, y float64) cell {
	return cell{max(0, int((v.term.Root().ScrollY+y-termInset)/lineHeight)), min(max(0, int((x-termInset)/cellWidth)), max(v.cols-1, 0))}
}

// ownMouse runs fn while the program does not have the mouse, so that the toolkit
// selects text, and keeps what it does from the program. It reports whether it
// could: not in the middle of an escape sequence.
func (v *termView) ownMouse(fn func()) bool {
	if !v.modes.Between() {
		return false
	}
	var off, on strings.Builder
	for _, n := range mouseModes {
		if yes, _ := v.modes.On(n); yes {
			fmt.Fprintf(&off, "\x1b[?%dl", n)
			fmt.Fprintf(&on, "\x1b[?%dh", n)
		}
	}
	muted := v.mute
	v.mute = true
	_, _ = v.term.Write([]byte(off.String()))
	fn()
	_, _ = v.term.Write([]byte(on.String()))
	v.mute = muted
	return true
}

// drag selects from one cell to another, both included, as the pointer would. The
// focus stays where it is, which the toolkit would move for a press: it cannot give
// it to something disabled.
func (v *termView) drag(from, to cell) {
	root := v.term.Root()
	event := func(phase fluidui.PointerPhase, at cell) {
		v.press(fluidui.PointerEvent{Phase: phase, Target: root.ID,
			X: termInset + (float64(at.col)+0.5)*cellWidth, Y: termInset + (float64(at.row)+0.5)*lineHeight - root.ScrollY})
	}
	was := root.Disabled
	root.Disabled = true
	event(fluidui.PointerPress, from)
	event(fluidui.PointerMove, to)
	event(fluidui.PointerCancel, to) // a release would open a link
	root.Disabled = was
}

// unselect takes the selection away. The toolkit does that only for a press that is
// the program's.
func (v *termView) unselect() {
	v.ownMouse(func() {
		root := v.term.Root()
		was := root.Disabled
		root.Disabled = true
		_, _ = v.term.Write([]byte("\x1b[?9h"))
		v.press(fluidui.PointerEvent{Phase: fluidui.PointerPress, Target: root.ID, X: termInset, Y: termInset})
		_, _ = v.term.Write([]byte("\x1b[?9l"))
		root.Disabled = was
	})
}

// pocket is a clipboard that nobody else sees.
type pocket struct{ text string }

func (p *pocket) ReadText() (string, error)   { return p.text, nil }
func (p *pocket) WriteText(text string) error { p.text = text; return nil }

// text is all that the terminal holds. The toolkit gives it away only as a selection
// that is copied, so afterwards nothing is selected.
func (v *termView) text() termText {
	text := v.copyRows(0, math.MaxInt32)
	v.unselect()
	if text == "" {
		return termText{}
	}
	return readText(strings.Split(text, "\n"))
}

// copyRows selects whole rows and returns their text.
func (v *termView) copyRows(from, to int) (text string) {
	v.ownMouse(func() {
		v.drag(cell{row: from}, cell{to, max(v.cols-1, 0)})
		text = v.selected()
	})
	return text
}

// selectText selects the characters from up to to.
func (v *termView) selectText(t termText, from, to int) {
	v.ownMouse(func() { v.drag(t.at[from], t.end(to-1)) })
}

// termText is the text of a terminal, with the place of each character. A row that is
// full goes on in the next one; other rows end with a newline.
type termText struct {
	chars []rune
	at    []cell
}

func readText(rows []string) termText {
	var t termText
	for i, row := range rows {
		text, col := strings.TrimRight(row, " "), 0
		for _, r := range text {
			w := ansi.StringWidth(string(r))
			at := cell{i, col}
			if w == 0 && col > 0 { // an accent of the character before it
				at = t.at[len(t.at)-1]
			}
			t.chars, t.at = append(t.chars, r), append(t.at, at)
			col += w
		}
		if text != row || row == "" {
			t.chars, t.at = append(t.chars, '\n'), append(t.at, cell{i, col})
		}
	}
	return t
}

// end is the last cell of a character, which may be two wide.
func (t termText) end(i int) cell {
	at := t.at[i]
	if ansi.StringWidth(string(t.chars[i])) == 2 {
		at.col++
	}
	return at
}

// index is the character in a cell, or -1.
func (t termText) index(c cell) int {
	i, _ := slices.BinarySearchFunc(t.at, c, func(at, c cell) int {
		switch {
		case at.before(c):
			return -1
		case c.before(at):
			return 1
		}
		return 0
	})
	if i < len(t.at) && t.at[i] == c && t.chars[i] != '\n' {
		return i
	}
	if i > 0 && t.at[i-1].row == c.row && t.end(i-1) == c && t.chars[i-1] != '\n' {
		return i - 1
	}
	return -1
}

// around are the characters about the one in a cell for which is is true.
func (t termText) around(c cell, is func(rune) bool) (from, to int) {
	i := t.index(c)
	if i < 0 || !is(t.chars[i]) {
		return 0, 0
	}
	for from = i; from > 0 && is(t.chars[from-1]); from-- {
	}
	for to = i + 1; to < len(t.chars) && is(t.chars[to]); to++ {
	}
	return from, to
}

func (t termText) line(c cell) (from, to int) {
	return t.around(c, func(r rune) bool { return r != '\n' })
}

// word is a word, a path or a number, or else the run of the same character.
func (t termText) word(c cell) (from, to int) {
	i := t.index(c)
	if i < 0 {
		return 0, 0
	}
	is := func(r rune) bool {
		return unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) || strings.ContainsRune("_-./~@%+", r)
	}
	if !is(t.chars[i]) {
		return t.around(c, func(r rune) bool { return r == t.chars[i] })
	}
	return t.around(c, is)
}

var webLink = regexp.MustCompile("(?i)https?://[^\\s\"'`<>│|]+")

// link is the address of a web page that is written over a cell, or "".
func (t termText) link(c cell) string {
	from, to := t.around(c, func(r rune) bool { return !unicode.IsSpace(r) })
	if from == to {
		return ""
	}
	word := string(t.chars[from:to])
	here := len(string(t.chars[from:t.index(c)]))
	for _, m := range webLink.FindAllStringIndex(word, -1) {
		link := strings.TrimRight(word[m[0]:m[1]], ".,;:!?")
		for _, pair := range []string{"()", "[]", "{}"} { // of the sentence about it
			if strings.HasSuffix(link, pair[1:]) && !strings.Contains(link, pair[:1]) {
				link = strings.TrimRight(link, pair[1:]+".,;:!?")
			}
		}
		if here >= m[0] && here < m[0]+len(link) {
			return link
		}
	}
	return ""
}

// joinBoxes has paint draw the characters for lines and blocks as high as a row of
// the terminal. In the font they are lower, which leaves gaps between the rows.
func joinBoxes(paint func(*fluidui.Renderer, fluidui.Rect)) func(*fluidui.Renderer, fluidui.Rect) {
	return func(r *fluidui.Renderer, b fluidui.Rect) {
		r.WithTextEffect(boxes{}, func() { paint(r, b) })
	}
}

type boxes struct{}

// The font's boxes reach from boxBottom to boxTop, in thousandths of its size, and
// their lines meet in the middle.
const (
	boxTop, boxBottom = 965.0, -285.0
	boxMiddle         = (boxTop + boxBottom) / 2
)

// boxScale fills the row and a little more, because the middle of a box is not
// exactly that of a row, and because edges that only touch leave a faint seam. For
// the latter boxes are a little wider too.
const (
	boxScale = lineHeight/((boxTop-boxBottom)/1000*fontSize) + 0.03
	boxWiden = 1.04
)

func (boxes) TextUnitStyle(label string, offset int) (fluidui.Transform, float64, bool) {
	if label[offset] < 0xe2 { // not in question, as nearly all text
		return fluidui.Transform{}, 1, false
	}
	var char rune
	for _, char = range label[offset:] {
		break
	}
	top, bottom, ok := boxInk(char)
	if !ok {
		return fluidui.Transform{}, 1, false
	}
	return fluidui.Transform{ScaleX: boxWiden, ScaleY: boxScale, OriginX: 0.5, OriginY: (top - boxMiddle) / (top - bottom)}, 1, true
}

// boxLine is half the height of the horizontal line in a character that does not go
// both up and down.
func boxLine(r rune) float64 {
	switch {
	case strings.ContainsRune("━┅┉╍╸╺╼╾┍┏┑┓┕┗┙┛┭┮┯┱┲┳┵┶┷┹┺┻", r):
		return 67
	case strings.ContainsRune("═╒╔╕╗╘╚╛╝╤╦╧╩", r):
		return 100
	case strings.ContainsRune("╵╷╹╻", r):
		return 0
	}
	return 33
}

// boxInk is how high and low a character for lines or blocks reaches in the font.
func boxInk(r rune) (top, bottom float64, ok bool) {
	const eighth = (boxTop - boxBottom) / 8
	switch {
	case r >= 0xe0b0 && r <= 0xe0b3: // the arrows of prompts
		return boxTop, boxBottom, true
	case r < 0x2500 || r > 0x259f, r >= 0x2571 && r <= 0x2573: // slanted lines would get steeper
		return 0, 0, false
	case strings.ContainsRune("─━┄┅┈┉╌╍═╴╶╸╺╼╾", r):
		return boxMiddle + boxLine(r), boxMiddle - boxLine(r), true
	case r >= 0x250c && r <= 0x2513, r >= 0x252c && r <= 0x2533, r >= 0x2552 && r <= 0x2557, r >= 0x2564 && r <= 0x2566,
		strings.ContainsRune("╭╮╷╻", r):
		return boxMiddle + boxLine(r), boxBottom, true
	case r >= 0x2514 && r <= 0x251b, r >= 0x2534 && r <= 0x253b, r >= 0x2558 && r <= 0x255d, r >= 0x2567 && r <= 0x2569,
		strings.ContainsRune("╯╰╵╹", r):
		return boxTop, boxMiddle - boxLine(r), true
	case strings.ContainsRune("▀▘▝", r):
		return boxTop, boxMiddle, true
	case r >= 0x2581 && r <= 0x2587: // from one eighth to seven
		return boxBottom + float64(r-0x2580)*eighth, boxBottom, true
	case r == '▔':
		return boxTop, boxTop - eighth, true
	case strings.ContainsRune("▖▗", r):
		return boxMiddle, boxBottom, true
	}
	return boxTop, boxBottom, true
}
