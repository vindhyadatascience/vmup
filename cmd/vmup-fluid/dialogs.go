//go:build !linux || desktop

package main

import (
	"fmt"
	"log"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/vindhyadatascience/vmup/internal/desktop"
)

// openDialog shows a small form over the window. Its last child has to be the
// row of buttons, from footer.
func (s *screen) openDialog(title, description string, width float64, children ...el) {
	s.showDialog(fluidui.Dialog(children...).Title(title).Description(description).Width(px(width)))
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
	cancel := button("dialog-cancel", "Cancel", 0, fluidui.Outline, func() { s.post(s.closeDialog) })
	return fluidui.FlexRow(append([]el{cancel}, actions...)...).ID("dialog-footer").Gap(space2)
}

// submit runs what a dialog is for. Its error is shown in the dialog, which
// stays; otherwise then is called, or the dialog closes if it is nil.
func (s *screen) submit(problem *fluidui.Property[string], fn func() error, then func()) {
	id := s.dialog
	problem.Set("")
	go func() {
		err := fn()
		s.post(func() {
			switch {
			case s.dialog != id:
			case err != nil:
				problem.Set(sentence(err.Error()))
			case then != nil:
				then()
			default:
				s.closeDialog()
			}
		})
	}()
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
