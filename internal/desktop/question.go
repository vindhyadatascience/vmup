package desktop

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/vindhyadatascience/vmup/internal/core"
)

// Question is put to the user in a dialog. Answer answers it.
type Question struct {
	ID      int    `json:"id"`
	Title   string `json:"title"`
	Text    string `json:"text,omitempty"`
	Confirm string `json:"confirm"` // label of the button that says yes
	// TypeName is what the user has to type before saying yes, if not empty.
	TypeName string `json:"typeName,omitempty"`
}

type question struct {
	Question
	answer chan bool
}

// questionFor words a question from core.
func questionFor(q core.Question) Question {
	switch q.Action {
	case core.ActionStopAll:
		return Question{
			Title:   "Stop all VMs?",
			Text:    "This closes every tunnel and stops every running VM, across all projects. Their disks are kept.",
			Confirm: "Stop All",
		}
	case core.ActionDestroy:
		return Question{
			Title:    "Destroy " + q.VM + "?",
			Text:     "This deletes the VM with its network and its boot disk, including everything on it. It cannot be undone. Data disks are kept.",
			Confirm:  "Destroy VM",
			TypeName: q.VM,
		}
	case core.ActionDeleteDisk:
		return Question{
			Title:    "Delete disk " + q.Disk + "?",
			Text:     "This deletes the disk and all data on it. It cannot be undone.",
			Confirm:  "Delete Disk",
			TypeName: q.Disk,
		}
	case core.ActionFormatDisk:
		return Question{
			Title:   "Format disk " + q.Disk + "?",
			Text:    "This erases all data on it.",
			Confirm: "Erase and Format",
		}
	case core.ActionSwitchData:
		return Question{Title: "Switch the data directory?", Text: q.Text, Confirm: "Switch"}
	case core.ActionMoveData:
		return Question{Title: "Move the data directory?", Text: q.Text, Confirm: "Move"}
	case core.ActionCreate, core.ActionUpdate:
		// Only asked if the plan the user has approved no longer holds.
		text := "This is not what you reviewed: something else changed the VM since."
		for _, ch := range q.Plan.Changes {
			text += fmt.Sprintf("\n%s: %s → %s", ch.Field, ch.From, ch.To)
		}
		return Question{Title: q.Text, Text: text, Confirm: "Continue"}
	case core.ActionResizeDisk: // likewise
		return Question{Title: q.Text, Confirm: "Continue",
			Text: fmt.Sprintf("Its size was changed since you reviewed this. It has %d GB now.", q.DiskPlan.FromGB)}
	}
	return Question{Title: q.Text, Confirm: "Continue"}
}

// ask puts q to the user and waits for the answer, which is no if ctx ends
// first. Several questions wait in line.
func (a *App) ask(ctx context.Context, q Question) bool {
	asked := &question{Question: q, answer: make(chan bool, 1)}
	a.change(func() {
		a.nextID++
		asked.ID = a.nextID
		a.asked = append(a.asked, asked)
	})
	defer a.change(func() {
		a.asked = slices.DeleteFunc(a.asked, func(other *question) bool { return other == asked })
	})
	if a.hooks.Show != nil {
		a.hooks.Show()
	}
	select {
	case yes := <-asked.answer:
		return yes && ctx.Err() == nil
	case <-ctx.Done():
		return false
	}
}

// Answer answers the question with that ID. It does nothing if the question has
// been answered or withdrawn.
func (a *App) Answer(id int, yes bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, q := range a.asked {
		if q.ID == id {
			select {
			case q.answer <- yes:
			default:
			}
		}
	}
}

// ConfirmQuit reports whether the program may quit now. If operations or
// terminals are running it returns false and asks the user; on yes it calls Hooks.Quit, and
// ConfirmQuit then returns true.
//
//wails:ignore
func (a *App) ConfirmQuit() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.quitting || a.ctx.Err() != nil {
		return true
	}
	running := ""
	for _, o := range a.ops {
		if o.Status == OpRunning && !o.target.login {
			running = o.Title
		}
	}
	var text []string
	if running != "" {
		text = append(text, "“"+running+"” is still running and will be cancelled.")
	}
	if n := a.runningTerminals(); n == 1 {
		text = append(text, "A terminal is still open and will be closed, with what is running in it.")
	} else if n > 1 {
		text = append(text, fmt.Sprintf("%d terminals are still open and will be closed, with what is running in them.", n))
	}
	if len(text) == 0 {
		return true
	}
	if a.askingQuit {
		return false
	}
	a.askingQuit = true
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		yes := a.ask(a.ctx, Question{
			Title:   "Quit vmup?",
			Text:    strings.Join(append(text, "Open tunnels stay open."), " "),
			Confirm: "Quit",
		})
		a.mu.Lock()
		a.askingQuit, a.quitting = false, yes
		a.mu.Unlock()
		if yes && a.hooks.Quit != nil {
			go a.hooks.Quit() // it calls Stop, which waits for this goroutine
		}
	}()
	return false
}
