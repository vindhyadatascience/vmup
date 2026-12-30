//go:build !linux || desktop

package main

import (
	"errors"
	"fmt"
	"log"
	"math"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/vindhyadatascience/vmup/internal/core"
	"github.com/vindhyadatascience/vmup/internal/desktop"
)

// openDialog shows a small form over the window. Its last child has to be the
// row of buttons, from footer.
func (s *screen) openDialog(title, description string, width float64, children ...el) {
	s.showDialog(fluidui.Dialog(children...).FooterID("dialog-footer").Title(title).Description(description).Width(px(width)))
}

func (s *screen) showDialog(d el) {
	s.closeDialog()
	s.dialogs++
	id := fmt.Sprint("dialog-", s.dialogs)
	s.dialog = id
	d = d.ID(id).Open().OnOpenChange(func(open bool) {
		if !open {
			s.post(func() { s.dropDialog(id) })
		}
	})
	if err := s.ui.AddChildTree("overlays", d); err != nil {
		log.Printf("dialog: %v", err)
		s.dialog = ""
	}
}

func (s *screen) closeDialog() {
	if s.dialog != "" {
		s.dropDialog(s.dialog)
	}
}

func (s *screen) dropDialog(id string) {
	if s.dialog == id {
		s.dialog = ""
	}
	if _, ok := s.ui.Lookup(id); ok {
		_ = s.ui.CloseOverlay(id)
		_ = s.ui.RemoveTree(id)
	}
}

// footer is the buttons of a dialog: the way out, then the way on.
func (s *screen) footer(actions ...el) el {
	name := "Cancel"
	if len(actions) == 0 {
		name = "Close"
	}
	cancel := button("dialog-cancel", name, 0, fluidui.Outline, func() { s.post(s.closeDialog) })
	busy := fluidui.NewSpinner().ID("dialog-busy").Size(16, 16).NoShrink()
	busy.Widget.Hidden = true
	return fluidui.FlexRow(append([]el{busy, cancel}, actions...)...).ID("dialog-footer").Gap(space2).Align(fluidui.AlignCenter)
}

// submit runs what a dialog is for. Its error is shown in the dialog, which
// stays; otherwise then is called, or the dialog closes if it is nil.
func (s *screen) submit(problem *fluidui.Property[string], fn func() error, then func()) {
	problem.Set("")
	s.submitOr(func(err error) { s.complain(problem, sentence(err.Error())) }, fn, then)
}

// submitOr is submit with another way to show the error. Until fn is done the
// dialog can only be cancelled, so that nothing is asked for twice.
func (s *screen) submitOr(failed func(error), fn func() error, then func()) {
	id := s.dialog
	release := s.holdDialog()
	go func() {
		err := fn()
		s.post(func() {
			if s.dialog != id {
				return
			}
			release()
			switch {
			case err != nil:
				failed(err)
			case then != nil:
				then()
			default:
				s.closeDialog()
			}
		})
	}()
}

// holdDialog disables the buttons of the open dialog other than Cancel, and shows
// that it is busy, until release is called.
func (s *screen) holdDialog() (release func()) {
	var held []*fluidui.Widget
	for _, info := range s.ui.Inspect() {
		if info.Parent != "dialog-footer" || info.Kind != fluidui.ButtonKind || info.ID == "dialog-cancel" {
			continue
		}
		if w, ok := s.ui.Lookup(info.ID); ok && !w.Disabled {
			w.Disabled = true
			held = append(held, w)
		}
	}
	s.show("dialog-busy", true)
	return func() {
		for _, w := range held {
			w.Disabled = false
		}
		s.show("dialog-busy", false)
	}
}

// sentence begins an error like one.
func sentence(t string) string {
	if t == "" {
		return t
	}
	return strings.ToUpper(t[:1]) + t[1:]
}

func (s *screen) problemText(id string, problem *fluidui.Property[string]) el {
	return fluidui.Text("").ID(id).FontSize(textBody).Color(s.palette().bad).Fluid().BindText(problem).
		BindVisible(fluidui.Computed(problem, func(t string) bool { return t != "" }))
}

// renderQuestion shows what the app itself asks, such as before it stops a VM.
func (s *screen) renderQuestion() {
	var q desktop.Question
	if s.state.Question != nil {
		q = *s.state.Question
	}
	asked := false
	s.region("overlays", q, func() el {
		if q.ID == 0 {
			return fluidui.FlexColumn()
		}
		asked = true
		return s.question(q)
	})
	if asked && q.TypeName != "" {
		s.ui.FocusWidget("question-name")
	}
}

// destructive are the answers after which something is lost.
func destructive(q desktop.Question) bool {
	return q.TypeName != "" || strings.HasPrefix(q.Confirm, "Erase")
}

func (s *screen) question(q desktop.Question) el {
	answer := func(yes bool) { go s.svc.Answer(q.ID, yes) }
	typed := fluidui.NewProperty("")
	variant := fluidui.Default
	if destructive(q) {
		variant = fluidui.Destructive
	}
	var children []el
	if q.TypeName != "" {
		children = append(children, field("question-name", "Type "+q.TypeName+" to confirm", "", fluidui.Input().BindValue(typed)))
	}
	yes := button("question-ok", q.Confirm, 0, variant, func() { answer(true) })
	if q.TypeName != "" {
		yes = yes.BindEnabled(fluidui.Computed(typed, func(t string) bool { return strings.TrimSpace(t) == q.TypeName }))
	}
	children = append(children, fluidui.FlexRow(
		button("question-cancel", "Cancel", 0, fluidui.Outline, func() { answer(false) }), yes,
	).ID("question-footer").Gap(space2))
	if q.TypeName != "" { // an alert dialog takes nothing but buttons
		return fluidui.FlexColumn(fluidui.Dialog(children...).ID("question").Title(q.Title).Description(q.Text).Open().Width(px(460)).
			OnOpenChange(func(open bool) {
				if !open {
					answer(false)
				}
			}))
	}
	return fluidui.FlexColumn(fluidui.NewAlertDialog(fluidui.AlertDialogProps{
		Title: q.Title, Description: q.Text, Open: true,
		Options: fluidui.AlertDialogOptions{CancelID: "question-cancel", FooterID: "question-footer"},
		OnOpenChange: func(open bool) {
			if !open {
				answer(false)
			}
		},
	}, children...).ID("question"))
}

// dialogForm are the fields of a dialog that can say what is wrong with them.
type dialogForm struct {
	s       *screen
	problem *fluidui.Property[string] // what is not about one field
	fields  []*dialogField
}

type dialogField struct {
	id      string
	core    string // what core calls its value
	missing string // what to say if it is empty, if it may not be
	value   *fluidui.Property[string]
	problem *fluidui.Property[string]
	widgets []string // more than one if there are several ways to enter it
}

func (s *screen) newDialogForm() *dialogForm {
	return &dialogForm{s: s, problem: fluidui.NewProperty("")}
}

// field adds a field for value, which control edits.
func (f *dialogForm) field(id, core, label, hint, missing string, value *fluidui.Property[string], control el) el {
	d := &dialogField{id: id, core: core, missing: missing, value: value, problem: fluidui.NewProperty("")}
	f.fields = append(f.fields, d)
	return f.also(d, id, label, hint, control)
}

// also adds another way to enter the value of a field.
func (f *dialogForm) also(d *dialogField, id, label, hint string, control el) el {
	d.widgets = append(d.widgets, id)
	return f.s.noteField(d.problem, id, label, hint, control.BindValue(d.value).OnChange(func(string) { f.say(d, "") }))
}

// say puts what is wrong at a field, or takes it away.
func (f *dialogForm) say(d *dialogField, problem string) {
	d.problem.Set(problem)
	for _, id := range d.widgets {
		if w, ok := f.s.ui.Lookup(id); ok {
			w.Invalid = problem != ""
		}
	}
}

// refuse shows why core did not take the form, at the field it is about if there is one.
func (f *dialogForm) refuse(err error) {
	var invalid *core.InvalidConfigError
	if errors.As(err, &invalid) {
		for _, d := range f.fields {
			if d.core == invalid.Field {
				f.say(d, sentence(invalid.Reason)+".")
				f.focus(d)
				return
			}
		}
	}
	f.s.complain(f.problem, sentence(err.Error()))
}

// focus puts the keyboard into a field, with its text selected to type over, and
// brings what is wrong with it into sight.
func (f *dialogForm) focus(d *dialogField) {
	for _, id := range d.widgets {
		if f.s.ui.FocusWidget(id) {
			_ = f.s.ui.SetSelection(id, 0, math.MaxInt32)
			f.s.post(func() { // once the text is shown, which its property does by a post too
				_ = f.s.ui.Layout(f.s.ui.Viewport) // it has no place until then
				f.s.ui.Reveal(id + "-problem")
			})
			return
		}
	}
}

// submit is screen.submit for the form, once all that has to be filled in is.
func (f *dialogForm) submit(fn func() error, then func()) {
	f.problem.Set("")
	var first *dialogField
	for _, d := range f.fields {
		problem := ""
		if strings.TrimSpace(d.value.Get()) == "" {
			problem = d.missing
		}
		if f.say(d, problem); problem != "" && first == nil {
			first = d
		}
	}
	if first != nil {
		f.focus(first)
		return
	}
	f.s.submitOr(f.refuse, fn, then)
}

// halves puts two fields of a dialog side by side.
func halves(id string, a, b el) el {
	half := func(e el) el { return e.Basis(px(0)).Grow(1).MinWidth(px(0)) }
	return fluidui.FlexRow(half(a), half(b)).ID(id).Gap(space3).Align(fluidui.AlignStart).Fluid()
}
