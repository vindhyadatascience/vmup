//go:build !linux || desktop

package main

import (
	"cmp"
	"image/color"
	"log"
	"math"
	"reflect"
	"runtime"

	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"

	"github.com/vindhyadatascience/vmup/internal/desktop"
)

// The components every screen is made of. design/desktop.md says when to
// use which.

type el = fluidui.Element

func px(v float64) fluidui.Length { return fluidui.Px(v) }

// region fills the container id with what build returns, unless inputs, which
// has to hold everything build reads, is as it was the last time. Focus, with
// the caret, and the place the user has scrolled to are kept. It runs on the UI goroutine.
func (s *screen) region(id string, inputs any, build func() el) {
	if last, ok := s.regions[id]; ok && reflect.DeepEqual(last, inputs) {
		return
	}
	body, scroll := id+"-body", id+"-scroll"
	focused := s.ui.Focused()
	anchor, caret, editing := s.ui.Selection(focused)
	at, scrolled := s.ui.ScrollState(scroll)
	if _, ok := s.regions[id]; ok {
		if err := s.ui.RemoveTree(body); err != nil {
			log.Printf("region %s: %v", id, err)
		}
	}
	s.regions[id] = inputs
	if err := s.ui.AddChildTree(id, build().ID(body)); err != nil {
		log.Printf("region %s: %v", id, err)
		_ = s.ui.AddChildTree(id, fluidui.FlexRow().ID(body)) // for the next RemoveTree
	}
	s.watchPresses(body)
	s.rebuilt = true
	if scrolled == nil && at.Offset.Y > 0 {
		_ = s.ui.ScrollTo(scroll, 0, at.Offset.Y)
	}
	if focused != "" && s.ui.Focused() != focused {
		if _, ok := s.ui.Lookup(focused); ok {
			s.ui.RestoreFocus(focused)
			if editing {
				_ = s.ui.SetSelection(focused, anchor, caret)
			}
		}
	}
}

// watchPresses has every control below the widget root say when it is pressed and
// let go, because render waits for the end of a click. The toolkit has no way to
// ask. Fields are left out: it does not tell them when a selection ends.
// Reported: https://github.com/wailsapp/wails/issues/6928
func (s *screen) watchPresses(root string) {
	below := map[string]bool{root: true}
	for _, info := range s.ui.Inspect() { // parents come first
		if !below[info.ID] && !below[info.Parent] {
			continue
		}
		below[info.ID] = true
		switch info.Kind {
		case fluidui.ButtonKind, fluidui.CheckboxKind, fluidui.SwitchKind, fluidui.ToggleKind, fluidui.ToggleGroupKind,
			fluidui.RadioKind, fluidui.TabKind, fluidui.SelectKind, fluidui.DropdownKind:
			if w, ok := s.ui.Lookup(info.ID); ok && w.OnPointer == nil {
				w.OnPointer = s.pointer
			}
		}
	}
}

// pointer hears the presses of the controls, and leaves them to the toolkit.
func (s *screen) pointer(e fluidui.PointerEvent) bool {
	switch e.Phase {
	case fluidui.PointerPress:
		s.pressed = true
	case fluidui.PointerRelease, fluidui.PointerCancel:
		s.pressed = false
		s.post(s.render) // after the click, which comes next
	}
	return false
}

// redone wraps the inputs of a region that is to be built again although they
// are the same.
type redone struct{ inputs any }

// scrollRegion is the scrolling part of a region: a column no wider than width.
func scrollRegion(region string, width float64, children ...el) el {
	return fluidui.ScrollArea(
		fluidui.FlexColumn(
			fluidui.FlexColumn(whole(children)...).ID(region+"-column").Gap(space5).Fluid().MaxWidth(px(width)).NoShrink(),
		).ID(region+"-page").Padding(space5, space6, space8, space6).Fluid(),
	).ID(region + "-scroll").Grow(1).Fluid().MinHeight(px(0))
}

// whole keeps elements from being squeezed to fit the window: it scrolls.
func whole(children []el) []el {
	for i := range children {
		children[i] = children[i].NoShrink()
	}
	return children
}

func text(id, t string) el { return fluidui.Text(t).ID(id).FontSize(textBody) }

func small(id, t string) el { return fluidui.Text(t).ID(id).FontSize(textSmall).Muted() }

func mono(id, t string) el {
	return fluidui.Text(t).ID(id).FontSize(textSmall).WithFontFamily(fluidui.MonospaceFont)
}

func icon(id string, glyph lucide.Icon, size float64, ink color.Color) el {
	return fluidui.NewIcon(glyph, fluidui.IconOptions{Color: ink}).ID(id).Size(size, size).NoShrink()
}

func spacer(id string) el { return fluidui.FlexRow().ID(id).Grow(1) }

func rule(id string) el { return fluidui.NewSeparator().ID(id).Fluid() }

// button is an ordinary button. A screen has one with the variant Default at
// most: the thing the user most likely came for.
func button(id, label string, glyph lucide.Icon, v fluidui.Variant, fn func()) el {
	b := fluidui.Button(label).ID(id).Variant(v).OnClick(fn).NoShrink()
	if glyph != 0 {
		b = b.Icon(glyph.Name())
	}
	return b
}

// link is a button without an edge, at the end of a section's title or a row.
// Its label ends where the text of the rows does, so its edge sticks out.
func (s *screen) link(id, name string, fn func()) el {
	const pad = 10.0
	e := fluidui.Button(name).ID(id).Variant(fluidui.Ghost).OnClick(fn).NoShrink().Height(px(28)).
		Width(px(s.nameWidth(name)+2*pad)).Margin(0, -pad, 0, 0)
	e.Widget.PaintControl = func(r *fluidui.Renderer, w *fluidui.Widget, st fluidui.ControlState) bool {
		s.measure(r, name)
		b, t := w.Bounds, r.Theme
		ink := t.Foreground
		switch {
		case st.Disabled:
			ink = paletteFor(t).disabledInk
		case st.Pressed:
			r.Fill(b, radiusRow, t.Border)
		case st.Hovered:
			r.Fill(b, radiusRow, t.Muted)
		}
		if st.Focused {
			focusRing(r, b, radiusRow)
		}
		label(r, fluidui.Rect{X: b.X + pad, Y: b.Y, W: b.W - pad, H: b.H}, name, textBody, 500, ink)
		return true
	}
	return e
}

// nameWidth is how wide a name is in a control that draws itself. Only the
// renderer can measure text, so it is a guess until the name was painted once.
func (s *screen) nameWidth(name string) float64 {
	return cmp.Or(s.widths[name], float64(len(name))*7)
}

// measure is called by what paints a name, and has the window laid out again
// when it finds the width.
func (s *screen) measure(r *fluidui.Renderer, name string) {
	if s.widths[name] == 0 {
		s.widths[name] = textWidth(r, name, textBody, 500) + 1
		s.post(func() {
			// Only where such names are: a button that is replaced while the user
			// clicks it does not notice.
			for _, id := range []string{"strip", "page"} {
				if last, ok := s.regions[id]; ok {
					s.regions[id] = redone{last}
				}
			}
			s.render()
		})
	}
}

// iconButton shows only an icon, so it needs a name, which is its tooltip too.
func iconButton(id, name string, glyph lucide.Icon, fn func()) el {
	return fluidui.Button("").ID(id).Icon(glyph.Name()).Variant(fluidui.Ghost).AccessibleName(name).WithTooltip(name).
		Size(28, 28).NoShrink().OnClick(fn)
}

// menu is a button with three dots and what does not deserve a button of its own.
func menu(id, name string, options []fluidui.SelectOption, pick func(string)) el {
	return fluidui.NewDropdownMenu("", fluidui.DropdownMenuProps{Options: options, OnAction: pick, Variant: fluidui.Ghost}).
		ID(id).Icon(lucide.Ellipsis.Name()).AccessibleName(name).WithTooltip(name).Size(32, 32).NoShrink()
}

// section is a titled card of rows with hairlines between them. trailing, which
// may be the zero Element, is at the end of the title.
func section(id, title string, trailing el, rows ...el) el {
	var inside []el
	for i, row := range rows {
		if i > 0 {
			inside = append(inside, rule(id+"-rule-"+string(rune('a'+i))))
		}
		inside = append(inside, row)
	}
	head := []el{fluidui.Text(title).ID(id + "-title").FontSize(textBody).Weight(600).Truncate(), spacer(id + "-gap")}
	if trailing.Widget != nil {
		head = append(head, trailing)
	}
	return namedBy(fluidui.FlexColumn(
		fluidui.FlexRow(head...).ID(id+"-head").Align(fluidui.AlignCenter).Gap(space1).Height(px(28)).Padding(0, space3+2, 0, 0).NoShrink(),
		fluidui.FlexColumn(inside...).ID(id+"-card").Fluid().
			Background(fluidui.Paint{Theme: fluidui.ColorCard}).Border(1, fluidui.Paint{Theme: fluidui.ColorBorder}).Radius(radiusCard).ClipContent(),
	).ID(id).Gap(6).Fluid(), id+"-title")
}

// formCard is a titled card of fields, whose title and edge are in line with those
// of a section beside it.
func formCard(id, title string, gap float64, children ...el) el {
	return namedBy(fluidui.FlexColumn(
		fluidui.FlexRow(fluidui.Text(title).ID(id+"-title").FontSize(textBody).Weight(600)).ID(id+"-head").Align(fluidui.AlignCenter).Height(px(28)).NoShrink(),
		fluidui.FlexColumn(whole(children)...).ID(id+"-card").Gap(gap).Padding(space4).Fluid().
			Background(fluidui.Paint{Theme: fluidui.ColorCard}).Border(1, fluidui.Paint{Theme: fluidui.ColorBorder}).Radius(radiusCard),
	).ID(id).Gap(6).Fluid(), id+"-title")
}

// row is one line of a section.
func row(id string, children ...el) el {
	return fluidui.FlexRow(children...).ID(id).Align(fluidui.AlignCenter).Gap(space3).Padding(space2, space3+2).MinHeight(px(44)).Fluid()
}

// fact is a row with a name and a value.
func fact(id, name string, value el, trailing ...el) el {
	if n := len(trailing); n > 0 { // the icon, not its button, ends where text would
		trailing[n-1] = trailing[n-1].Margin(0, -6, 0, 0)
	}
	return row(id, append([]el{
		small(id+"-name", name).Width(px(96)).NoShrink(),
		value.Grow(1).MinWidth(px(0)),
	}, trailing...)...).MinHeight(px(38)).Padding(5, space3+2)
}

// field is a labelled control of a form, with a line that explains it.
func field(id, label, hint string, control el) el {
	parts := []el{
		fluidui.NewLabel(label).ID(id + "-label").For(id).FontSize(textBody),
		described(control.ID(id).AccessibleName(label), id+"-problem", id+"-hint").Fluid().NoShrink(),
	}
	if hint != "" {
		parts = append(parts, small(id+"-hint", hint).Fluid())
	}
	return fluidui.FlexColumn(parts...).ID(id + "-field").Gap(6).Fluid().NoShrink()
}

// pair puts two fields side by side, or one above the other in a narrow window.
func (s *screen) pair(id string, a, b el) el {
	if s.compact() {
		return fluidui.FlexColumn(a, b).ID(id).Gap(space4).Fluid()
	}
	half := func(e el) el { return e.Basis(px(0)).Grow(1).MinWidth(px(0)) }
	return fluidui.FlexRow(half(a), half(b)).ID(id).Gap(space4).Align(fluidui.AlignStart).Fluid()
}

// twoColumns puts the parts of a form side by side in a wide window, each as wide
// as the form is on its own, and otherwise below each other in the same order.
func (s *screen) twoColumns(id string, left, right []el) []el {
	if !s.wide() {
		return append(left, right...)
	}
	column := func(id string, children []el) el {
		return fluidui.FlexColumn(whole(children)...).ID(id).Gap(space5).Basis(px(0)).Grow(1).MinWidth(px(0))
	}
	return []el{fluidui.FlexRow(column(id+"-left", left), column(id+"-right", right)).ID(id).Gap(space5).Align(fluidui.AlignStart).Fluid()}
}

// formColumns is the width of a page made with twoColumns.
func (s *screen) formColumns() float64 {
	if s.wide() {
		return widePage
	}
	return formWidth
}

// empty says why there is nothing here and offers what to do about it.
func empty(id string, glyph lucide.Icon, title, description string, actions ...el) el {
	return fluidui.FlexColumn(
		icon(id+"-icon", glyph, 32, fluidui.ColorMutedForeground),
		fluidui.Text(title).ID(id+"-title").FontSize(textTitle).Weight(600).TextAlign(fluidui.TextAlignCenter),
		text(id+"-text", description).Muted().TextAlign(fluidui.TextAlignCenter).MaxWidth(px(380)),
		fluidui.FlexRow(actions...).ID(id+"-actions").Gap(space2).Margin(space2, 0, 0, 0).Wrap().Justify(fluidui.JustifyCenter),
	).ID(id).Gap(space2).Center().Fill().Padding(space6)
}

// Status is told by shape, then colour, and in words beside it.

func drawStatus(r *fluidui.Renderer, b fluidui.Rect, state desktop.VMState) {
	p := paletteFor(r.Theme)
	size := min(b.W, b.H)
	c := fluidui.Rect{X: b.X + (b.W-size)/2, Y: b.Y + (b.H-size)/2, W: size, H: size}
	switch state {
	case desktop.VMRunning: // full
		r.Fill(c.Inset(1), size/2, p.ok)
	case desktop.VMStopped: // hollow
		r.Border(c.Inset(1), size/2, 1.75, p.dim)
	case desktop.VMChanging: // half
		r.Border(c.Inset(1), size/2, 1.75, p.warn)
		half := c.Inset(1)
		half.W /= 2
		r.Clip(half, 0, func() { r.Fill(c.Inset(1), size/2, p.warn) })
	default:
		_ = r.DrawIcon(c.Inset(-1), lucide.TriangleAlert, fluidui.IconOptions{Color: p.bad})
	}
}

func statusGlyph(id string, state desktop.VMState) el {
	return fluidui.NewCustom(func(r *fluidui.Renderer, b fluidui.Rect) { drawStatus(r, b, state) }).ID(id).Size(12, 12).NoShrink()
}

func statusWord(vm desktop.VM) string {
	switch vm.Status {
	case "RUNNING":
		return "Running"
	case "TERMINATED", "STOPPED":
		return "Stopped"
	case "SUSPENDED":
		return "Suspended"
	case "PROVISIONING", "STAGING":
		return "Starting…"
	case "STOPPING", "PENDING_STOP":
		return "Stopping…"
	case "SUSPENDING":
		return "Suspending…"
	case "REPAIRING":
		return "Being repaired…"
	}
	return "Status unknown"
}

// opGlyph is an operation's status, as an icon and its colour.
func opGlyph(p palette, o desktop.Op) (lucide.Icon, color.Color) {
	switch o.Status {
	case desktop.OpDone:
		return lucide.CircleCheck, p.ok
	case desktop.OpFailed:
		return lucide.CircleX, p.bad
	case desktop.OpPartial:
		return lucide.TriangleAlert, p.warn
	case desktop.OpCancelled:
		return lucide.CircleMinus, p.dim
	}
	return lucide.LoaderCircle, p.warn
}

func focusRing(r *fluidui.Renderer, b fluidui.Rect, radius float64) {
	r.Border(b.Inset(1), radius, 2, r.Theme.Ring)
}

// tile is a button that draws itself: the rows of the sidebar and lists, and the
// tabs. It belongs in a container made with listed. paint gets the place inside the padding and the ink to use.
func tile(id, name string, selected bool, fn func(), paint func(r *fluidui.Renderer, b fluidui.Rect, ink fluidui.Theme)) el {
	e := choice(fluidui.Button("").ID(id).Variant(fluidui.Ghost).AccessibleName(name).OnClick(fn), selected)
	e.Widget.PaintControl = func(r *fluidui.Renderer, w *fluidui.Widget, st fluidui.ControlState) bool {
		t := r.Theme
		switch {
		case selected:
			r.Fill(w.Bounds, radiusRow, t.Accent)
			t.Foreground, t.MutedForeground = t.AccentForeground, t.AccentForeground
		case st.Pressed:
			r.Fill(w.Bounds, radiusRow, t.Border)
		case st.Hovered:
			hover := t.Border
			hover.A = 130
			r.Fill(w.Bounds, radiusRow, hover)
		}
		if st.Focused {
			focusRing(r, w.Bounds, radiusRow)
		}
		paint(r, w.Bounds, t)
		return true
	}
	return e
}

// label draws one line of text that ends in … if it does not fit.
func label(r *fluidui.Renderer, b fluidui.Rect, t string, size float64, weight int, ink color.Color) {
	r.DrawIconLabel(b, t, fluidui.IconSlots{}, fluidui.TextProps{Size: size, Weight: weight, Truncate: true}, ink)
}

func textWidth(r *fluidui.Renderer, t string, size float64, weight int) float64 {
	w, _ := r.Measure(t, size, weight)
	return math.Ceil(w)
}

// Shortcuts. On macOS they use Command. Elsewhere Control alone belongs to the
// programs in the terminals, so they use Control and Shift.

func command(m fluidui.Modifiers) (pressed, shift bool) {
	if runtime.GOOS == "darwin" {
		return m.Meta && !m.Control && !m.Alt, m.Shift
	}
	return m.Control && m.Shift && !m.Meta, m.Alt
}

func keys(key string) string {
	if runtime.GOOS == "darwin" {
		return "⌘" + key
	}
	return "Ctrl+Shift+" + key
}

func shiftKeys(key string) string {
	if runtime.GOOS == "darwin" {
		return "⇧⌘" + key
	}
	return "Ctrl+Shift+Alt+" + key
}
