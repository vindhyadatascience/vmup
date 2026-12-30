//go:build !linux || desktop

package main

import (
	"strings"

	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/vindhyadatascience/vmup/internal/desktop"
)

// What a screen reader is told beyond the names of the controls: what belongs
// together, which row is chosen, what explains a field, and what happens
// elsewhere in the window.

func semantics(e el, set func(*fluidui.AccessibilityOptions)) el {
	if e.Widget != nil {
		var a fluidui.AccessibilityOptions
		if was := e.Widget.Accessibility; was != nil {
			a = *was
		}
		set(&a)
		e.Widget.Accessibility = &a
	}
	return e
}

// named gives a container a name, so that it is told when the reader enters it.
func named(e el, name string) el {
	return semantics(e, func(a *fluidui.AccessibilityOptions) { a.Label = &name })
}

// namedBy is named with the text of another widget.
func namedBy(e el, by string) el {
	return semantics(e, func(a *fluidui.AccessibilityOptions) { a.LabelledBy = []string{by} })
}

// listed makes a container a list of tiles or tabs, of which one is chosen.
func listed(e el, name string) el {
	return semantics(named(e, name), func(a *fluidui.AccessibilityOptions) { a.Role = fluidui.AccessibilityList })
}

// choice makes a button a row of a list, because the toolkit tells of a button
// that is chosen only there.
func choice(e el, chosen bool) el {
	e.Widget.Checked = chosen
	return semantics(e, func(a *fluidui.AccessibilityOptions) { a.Role = fluidui.AccessibilityListItem })
}

// unspoken leaves a container out that is there for the layout only, so that what
// is in it counts as a child of the list around it.
func unspoken(e el) el {
	return semantics(e, func(a *fluidui.AccessibilityOptions) { a.Role = fluidui.AccessibilityPresentation })
}

// described ties a field to the texts that explain it. Those that do not exist are
// left out by the toolkit.
func described(e el, by ...string) el {
	return semantics(e, func(a *fluidui.AccessibilityOptions) { a.DescribedBy = by })
}

// say has a screen reader say something that shows up away from the focus.
func (s *screen) say(urgent bool, parts ...string) {
	var words []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			words = append(words, strings.TrimRight(p, "."))
		}
	}
	if len(words) > 0 && s.ui != nil {
		s.ui.AnnounceAccessibility(strings.Join(words, ". "), urgent)
	}
}

// complain shows a problem that is not about one field, and says it.
func (s *screen) complain(at *fluidui.Property[string], problem string) {
	at.Set(problem)
	s.say(true, problem)
}

// sayEnded says how an operation ended that the page shown has the news of.
func (s *screen) sayEnded(o desktop.Op) {
	switch o.Status {
	case desktop.OpDone:
		s.say(false, finished(o.Title))
	case desktop.OpCancelled:
		s.say(false, o.Title+": cancelled")
	default:
		s.say(true, unfinished(o), sentence(o.Message))
	}
}
