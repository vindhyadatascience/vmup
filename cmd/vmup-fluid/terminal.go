//go:build !linux || desktop

package main

import (
	"fmt"
	"log"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/vindhyadatascience/vmup/internal/desktop"
	"github.com/vindhyadatascience/vmup/internal/pty"
)

// fontSize is the terminals' font size in logical pixels.
const fontSize = 13

// ringInset is how far a terminal reaches out of its box, which cuts it off: the
// toolkit's ring around the focus has round corners that would show inside.
const ringInset = 3

// termView connects a FluidUI terminal to one of the PTY manager's terminals.
// It lives on the UI goroutine.
type termView struct {
	id     int
	svc    *desktop.App
	ui     *fluidui.UI
	term   *fluidui.Terminal
	send   func(string)         // to the program
	resize func(cols, rows int) // the program's terminal
	offset int64                // how far the output has been written to term
	quiet  bool                 // replaying output whose queries were answered before
	modes  pty.Modes            // that the program has set
	cols   int
	rows   int
	dark   *bool // the theme it has

	// What termglass.go needs.
	press          func(fluidui.PointerEvent) bool // the toolkit's own handlers
	key            func(fluidui.Key, fluidui.Modifiers) bool
	mute           bool    // the program is not to hear of what is done to term
	still          bool    // what is sent is not typed, so it does not scroll
	wheelX, wheelY float64 // not yet passed on
	clicks         clicks

	// What termspeech.go needs.
	shown       shownText
	asked       *string // takes the answer to a question of vmup's own
	cursor      cell    // counted from the top of the screen
	cursorOld   bool    // there was output since
	cursorKnown bool
	composing   *composition
	alt         time.Time // when a key was last pressed with Alt
	pressed     bool      // the pointer is down on it
}

func (v *termView) box() string { return fmt.Sprintf("term-%d-box", v.id) }

// syncTerminals adds a view for each terminal that is new in the state and
// removes those of terminals that are gone. It runs on the UI goroutine.
func (s *screen) syncTerminals() {
	ids := map[int]bool{}
	for _, t := range s.state.Terminals {
		ids[t.ID] = true
		if s.terms[t.ID] == nil {
			if err := s.addTerminal(t.ID); err != nil {
				log.Printf("terminal %d: %v", t.ID, err)
			}
		}
	}
	for id, v := range s.terms {
		if !ids[id] {
			_ = s.ui.RemoveTree(v.box())
			delete(s.terms, id)
		}
	}
}

// openTerminal opens a terminal on a VM, or on this computer, and goes there.
func (s *screen) openTerminal(vm string) {
	s.do("Could not open the terminal", func() error {
		open := s.svc.OpenShell
		if vm != "" {
			open = func() (int, error) { return s.svc.OpenVMTerminal(vm) }
		}
		id, err := open()
		if err == nil {
			s.showNew(vm, id)
		}
		return err
	})
}

// openBelow opens a terminal below a VM's overview and stays there.
func (s *screen) openBelow(vm string) {
	s.do("Could not open the terminal", func() error {
		id, err := s.svc.OpenVMTerminal(vm)
		if err == nil {
			s.showBelow(vm, id)
		}
		return err
	})
}

// reopenTerminal starts an ended terminal's program again.
func (s *screen) reopenTerminal(vm string, id int) {
	show := s.showNew
	if s.at.term() == 0 {
		show = s.showBelow
	}
	s.do("Could not open the terminal", func() error {
		id, err := s.svc.ReopenTerminal(id)
		if err == nil {
			show(vm, id)
		}
		return err
	})
}

// showNew goes to a new terminal, which the state may not have yet.
func (s *screen) showNew(vm string, id int) {
	s.withNew(func() { s.go_(place{pageMachine, vm, strconv.Itoa(id)}) })
}

// showBelow is showNew for one below the VM's overview, if that is still shown.
func (s *screen) showBelow(vm string, id int) {
	s.withNew(func() {
		s.last[vm] = id
		s.render()
		if s.below() == id {
			s.focusTerminal(id)
		}
	})
}

func (s *screen) withNew(show func()) {
	st := s.svc.State()
	s.post(func() {
		if st.Seq >= s.state.Seq {
			s.state = st
		}
		s.syncTerminals()
		show()
	})
}

func (s *screen) focusTerminal(id int) {
	if v := s.terms[id]; v != nil {
		_ = s.ui.Focus(v.term.Root().ID) // without the ring of FocusWidget
	}
}

// shown are the terminals to show: the chosen one, and with s.split the one
// after it, or before it if it is the last.
func (s *screen) shown() []int {
	id := s.term()
	if id == 0 {
		return nil
	}
	if !s.split || s.compact() {
		return []int{id}
	}
	all := s.sessions(s.at.vm)
	i := slices.IndexFunc(all, func(t desktop.Terminal) bool { return t.ID == id })
	switch {
	case i < 0 || len(all) < 2:
		return []int{id}
	case i+1 < len(all):
		return []int{id, all[i+1].ID}
	}
	return []int{all[i-1].ID, id}
}

// layoutTerminals shows those and hides the others, each with its theme.
func (s *screen) layoutTerminals() {
	shown := s.shown()
	theme := s.palette().terminal()
	for id, v := range s.terms {
		v.term.Root().Hidden = !slices.Contains(shown, id)
		v.describe(s.terminalName(id))
		if box, ok := s.ui.Lookup(v.box()); ok {
			box.Hidden = v.term.Root().Hidden
			if line, ok := s.ui.Lookup(v.box() + "-focus"); ok {
				line.Hidden = len(shown) < 2
			}
			box.Surface = &fluidui.SurfaceStyle{Fill: fluidui.Solid(theme.Background)}
		}
		if v.dark == nil || *v.dark != s.palette().dark {
			dark := s.palette().dark
			v.dark = &dark
			_ = v.term.SetTheme(&theme)
		}
	}
}

// terminalName is what a screen reader calls a terminal: as its tab, with where it is.
func (s *screen) terminalName(id int) string {
	for _, t := range s.state.Terminals {
		if t.ID != id {
			continue
		}
		where := "this computer"
		if t.VM != "" {
			where = t.VM
		}
		all := s.sessions(t.VM)
		return tabName(t, slices.IndexFunc(all, func(o desktop.Terminal) bool { return o.ID == id })) + " on " + where
	}
	return "Terminal"
}

func (s *screen) addTerminal(id int) error {
	v := &termView{id: id, svc: s.svc, send: func(text string) { _ = s.svc.TypeInTerminal(id, text) },
		resize: func(cols, rows int) { _ = s.svc.ResizeTerminal(id, cols, rows) }}
	if err := s.buildTerminal(v); err != nil {
		return err
	}
	s.terms[id] = v
	rest, err := v.attach()
	s.queueOutput(rest)
	return err
}

// buildTerminal adds the widgets of a view.
func (s *screen) buildTerminal(v *termView) error {
	id := v.id
	v.ui = s.ui
	// The box cuts off the ring that the toolkit draws around a terminal with the
	// focus, which has a cursor to show that. Side by side a line on top does.
	box := v.box()
	if err := s.ui.AddChildTree("terms-row", fluidui.FlexColumn(
		fluidui.NewCustom(func(r *fluidui.Renderer, b fluidui.Rect) {
			if len(s.shown()) > 1 && s.ui.Focused() == fmt.Sprintf("term-%d", id) {
				r.Fill(b, 0, r.Theme.Ring)
			}
		}).ID(box+"-focus").Height(px(2)).Fluid().NoShrink(),
		fluidui.FlexRow().ID(box+"-clip").Grow(1).Basis(px(0)).Fluid().MinHeight(px(0)).Margin(space1, 0, 0, space2).ClipContent(),
	).ID(box).Grow(1).Basis(px(0)).MinWidth(px(0)).MinHeight(px(0))); err != nil {
		return err
	}
	term, err := s.ui.AddTerminal(fluidui.TerminalOptions{
		ID:     fmt.Sprintf("term-%d", id),
		Parent: box + "-clip",
		Flex: &fluidui.FlexStyle{Grow: 1, MinWidth: fluidui.Px(0), MinHeight: fluidui.Px(0),
			Margin: fluidui.Edges{Top: -ringInset, Right: -ringInset, Bottom: -ringInset, Left: -ringInset}},
		Scrollback: 5000,
		FontSize:   fontSize,
		OnInput:    v.input,
		OnResponse: func(text string) {
			if v.asked != nil {
				*v.asked += text
			} else if !v.quiet {
				v.send(fixReply(text))
			}
		},
		OnResize: func(cols, rows int) { // a program asked for 80 or 132 columns
			v.cols, v.rows = cols, rows
			v.resize(cols, rows)
			v.changed()
		},
		OnLink: func(link string) { _ = s.svc.OpenLink(link) },
	})
	if err != nil {
		return err
	}
	v.term = term
	if err := s.ui.AddChildTree(box+"-clip", s.glass(v)); err != nil {
		return err
	}
	if w, ok := s.ui.Lookup(term.Root().ID + "::screen"); ok && w.Paint != nil {
		w.Paint = joinBoxes(w.Paint)
	}
	term.Root().TextInputSource = v
	v.describe("Terminal")
	v.changed()
	v.press = term.Root().OnPointer
	// The terminal's own handler sends Enter, the arrows, Ctrl-C and so on.
	v.key = term.Root().OnKey
	term.Root().OnKey = func(key fluidui.Key, mods fluidui.Modifiers) bool {
		v.noteAlt(key, mods)
		return s.clipboardKey(v, key, mods) || s.shortcut(key, mods) || v.key != nil && v.key(key, mods)
	}
	return nil
}

// attach has the output that comes from now on sent, and returns what there is of
// it already that is still to be written. If what follows on what was written is
// gone, the terminal begins anew.
func (v *termView) attach() (rest pty.Output, err error) {
	r, err := v.svc.AttachTerminal(v.id)
	if err != nil {
		return rest, err
	}
	if v.offset == 0 || v.offset < r.Offset {
		_ = v.term.Clear()
		v.changed()
		v.modes = pty.Modes{}
		if r.Cols > 0 && r.Rows > 0 && (v.cols == 0 || v.rows == 0) {
			_ = v.term.Resize(r.Cols, r.Rows)
		}
		seen := min(max(r.Seen-r.Offset, 0), int64(len(r.Data)))
		v.quiet = true
		v.write(r.Restore)
		v.write(r.Data[:seen])
		v.quiet = false
		v.offset = r.Offset + seen
	}
	written := min(v.offset-r.Offset, int64(len(r.Data)))
	v.svc.AckTerminal(v.id, v.offset)
	return pty.Output{ID: v.id, Offset: v.offset, Data: r.Data[written:]}, nil
}

func (v *termView) write(p []byte) {
	full := v.modes.FullScreen()
	_, _ = v.modes.Write(p)
	_, _ = v.term.Write(p)
	v.changed()
	if v.modes.FullScreen() != full {
		v.unselect() // the text selected is gone
	}
}

// input sends what is typed to the program. Like in other terminals the end of the
// output comes back into sight, and nothing stays selected.
func (v *termView) input(text string) {
	if v.mute {
		return
	}
	if !v.still && text != "\x1b[I" && text != "\x1b[O" { // those tell of the focus
		_ = v.term.SetFollowOutput(true)
		v.unselect()
	}
	v.send(text)
}

// output writes a piece of output, unless it was written already. If some is
// missing before it, output returns what is to be written instead.
func (v *termView) output(out pty.Output) (instead pty.Output) {
	end := out.Offset + int64(len(out.Data))
	switch {
	case end <= v.offset:
		return instead
	case out.Offset > v.offset:
		instead, err := v.attach()
		if err != nil {
			log.Printf("terminal %d: %v", v.id, err)
		}
		return instead
	}
	v.write(out.Data[v.offset-out.Offset:])
	v.offset = end
	v.svc.AckTerminal(v.id, v.offset)
	return instead
}

// fit sizes each terminal to fill its place, and tells its program. It runs
// on the UI goroutine before each frame and reports whether it changed
// anything. The toolkit's terminal does not do it:
// https://github.com/wailsapp/wails/discussions/6929
func (s *screen) fit() bool {
	changed := false
	cellW, lineH := cellWidth, lineHeight
	for _, v := range s.terms {
		b := v.term.Root().Bounds
		if v.term.Root().Hidden || b.W <= 0 || b.H <= 0 {
			continue
		}
		// The screen is the cells and 8 pixels about them; keep clear of the
		// scroll bar too, or the screen scrolls sideways.
		cols := max(20, int((b.W-16-12)/cellW))
		rows := max(4, int((b.H-16)/lineH))
		if cols == v.cols && rows == v.rows {
			continue
		}
		if err := v.term.Resize(cols, rows); err != nil {
			continue
		}
		v.cols, v.rows = cols, rows
		v.resize(cols, rows)
		v.changed()
		changed = true
	}
	return changed
}

// clipboardKey copies and pastes, which the toolkit's terminal leaves to the
// application: Cmd-C and Cmd-V on macOS, Ctrl-Shift-C and Ctrl-Shift-V
// elsewhere, where Ctrl-C has to reach the program. Suggested to the toolkit:
// https://github.com/wailsapp/wails/discussions/6929
func (s *screen) clipboardKey(v *termView, key fluidui.Key, mods fluidui.Modifiers) bool {
	shortcut := mods.Meta && !mods.Control && !mods.Alt
	if runtime.GOOS != "darwin" {
		shortcut = mods.Control && mods.Shift && !mods.Alt && !mods.Meta
	}
	if !shortcut {
		return false
	}
	switch key {
	case "c", "C":
		v.term.CopySelection()
		return true
	case "v", "V":
		s.ui.ReadClipboardText(func(text string, err error) {
			if err == nil && text != "" {
				_ = v.term.SendPaste(text)
			}
		})
		return true
	}
	return false
}

// fixReply works around the toolkit's terminal (Wails v3.2.0) answering
// XTQMODKEYS, CSI ? 4 m, with the report wrapped in a DCS: ESC P 1 $ r
// CSI > 4 ; 2 m ESC \. xterm sends the CSI alone, which is what vim expects:
// vim takes what it cannot parse for typed keys, and asks again and again.
// Reported: https://github.com/wailsapp/wails/issues/6927
func fixReply(text string) string {
	inner, ok := strings.CutPrefix(text, "\x1bP1$r\x1b[>4")
	if !ok {
		return text
	}
	inner, ok = strings.CutSuffix(inner, "\x1b\\")
	if !ok {
		return text
	}
	return "\x1b[>4" + inner
}
