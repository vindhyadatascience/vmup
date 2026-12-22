package desktop

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/vindhyadatascience/vmup/internal/core"
)

// OpStatus is how far an operation has got.
type OpStatus string

const (
	OpRunning   OpStatus = "running"
	OpDone      OpStatus = "done"
	OpPartial   OpStatus = "partial" // done, but not all of it worked
	OpFailed    OpStatus = "failed"
	OpCancelled OpStatus = "cancelled"
)

// Op is an operation the user started.
type Op struct {
	ID int    `json:"id"`
	VM string `json:"vm,omitempty"` // empty if it is not about one VM
	// Login is which login this is, or empty if it is something else.
	Login      core.AuthKind `json:"login,omitempty"`
	Title      string        `json:"title"`
	Status     OpStatus      `json:"status"`
	Cancelling bool          `json:"cancelling"`
	// Message is why it failed or what did not work.
	Message string `json:"message,omitempty"`
	// NeedsLogin is the login that is missing, if that is why it failed.
	NeedsLogin core.AuthKind `json:"needsLogin,omitempty"`
	Started    int64         `json:"started"`         // Unix milliseconds
	Ended      int64         `json:"ended,omitempty"` // likewise
}

// Line is a line of an operation's log. A line with the Op and Index of an
// earlier one replaces it.
type Line struct {
	Op    int    `json:"op"`
	Index int    `json:"index"`
	Text  string `json:"text"`
	Level Level  `json:"level"`
}

// Level says how to show a Line.
type Level string

const (
	LevelStep    Level = "step"
	LevelOutput  Level = "output" // from a tool the operation ran
	LevelWarning Level = "warning"
)

type operation struct {
	Op
	resource string // what no other operation may touch meanwhile
	cancel   context.CancelFunc
	lines    []Line
	redraw   bool // the next line replaces the last one
}

// Resources of operations that are not about one VM. No VM can have these names.
const (
	allVMs = "*"
	logins = "#login"
)

// conflict reports whether two operations may not run at once.
func conflict(a, b string) bool {
	if a == logins || b == logins {
		return a == b
	}
	return a == b || a == allVMs || b == allVMs
}

// partialError means an operation finished, but not all of it worked.
type partialError struct{ msg string }

func (e *partialError) Error() string { return e.msg }

// start runs fn in the background as an operation and returns its ID. fn gets a
// Core of its own, whose events go to the operation's log and whose questions
// end with it.
func (a *App) start(resource, vm, title string, fn func(ctx context.Context, c *core.Core, o *operation) error) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.ctx.Err() != nil {
		return 0, errors.New("vmup is quitting")
	}
	for _, o := range a.ops {
		if o.Status == OpRunning && conflict(o.resource, resource) {
			return 0, fmt.Errorf("%q is still running: wait for it or cancel it first", o.Title)
		}
	}
	a.nextID++
	ctx, cancel := context.WithCancel(a.ctx)
	o := &operation{
		Op:       Op{ID: a.nextID, VM: vm, Title: title, Status: OpRunning, Started: time.Now().UnixMilli()},
		resource: resource,
		cancel:   cancel,
	}
	a.ops = append(a.ops, o)
	for i := 0; len(a.ops) > maxOps && i < len(a.ops); {
		if a.ops[i].Status == OpRunning {
			i++
		} else {
			a.ops = slices.Delete(a.ops, i, i+1)
		}
	}

	c := &core.Core{
		GCloud:     a.core.GCloud,
		Terraform:  a.core.Terraform,
		Tunnels:    a.core.Tunnels,
		FrontEnd:   a.core.FrontEnd,
		SSHTimeout: a.core.SSHTimeout,
		Events:     func(e core.Event) { a.logEvent(o, e) },
		Confirm:    func(q core.Question) bool { return a.ask(ctx, questionFor(q)) },
	}
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		defer cancel()
		err := fn(ctx, c, o)
		var declined *core.DeclinedError
		if !errors.As(err, &declined) {
			// Before the operation counts as ended, so that the VM does not
			// show its old status in between.
			a.mu.Lock()
			a.opsEnded++
			a.mu.Unlock()
			if resource == logins || err != nil {
				a.checkPreflight() // the login may have expired
			}
			a.readVMs()
		}
		a.change(func() { o.finish(ctx, err) })
	}()
	a.publish()
	return o.ID, nil
}

func (o *operation) finish(ctx context.Context, err error) {
	o.Ended = time.Now().UnixMilli()
	o.Cancelling = false
	var (
		partial  *partialError
		declined *core.DeclinedError
		auth     *core.AuthError
	)
	switch {
	case err == nil:
		o.Status = OpDone
	case ctx.Err() != nil, errors.As(err, &declined):
		o.Status = OpCancelled
	case errors.As(err, &partial):
		o.Status, o.Message = OpPartial, partial.msg
	default:
		o.Status, o.Message = OpFailed, err.Error()
		if errors.As(err, &auth) {
			o.NeedsLogin = auth.Kind
		}
	}
}

func (a *App) logEvent(o *operation, e core.Event) {
	level, replace := LevelStep, false
	switch e := e.(type) {
	case core.Output:
		level, replace = LevelOutput, e.Replace
	case core.Warning, core.TunnelFailed:
		level = LevelWarning
	}
	a.log(o, level, e.String(), replace)
}

// log adds a line to the operation's log. replace means the next one is to
// overwrite it.
func (a *App) log(o *operation, level Level, text string, replace bool) {
	a.change(func() {
		line := Line{Op: o.ID, Index: len(o.lines), Text: text, Level: level}
		if o.redraw {
			line.Index--
			o.lines[line.Index] = line
		} else {
			o.lines = append(o.lines, line)
		}
		o.redraw = replace
		a.pending = append(a.pending, line)
	})
}

// StartVM starts a VM if it is not running and opens its tunnels.
func (a *App) StartVM(name string) (int, error) {
	return a.start(name, name, "Start "+name, func(ctx context.Context, c *core.Core, _ *operation) error {
		res, err := c.StartVM(ctx, name)
		if err != nil {
			return err
		}
		return tunnelsError(res.Tunnels)
	})
}

// StopVM asks first, then closes a VM's tunnels and stops it.
func (a *App) StopVM(name string) (int, error) {
	return a.start(name, name, "Stop "+name, func(ctx context.Context, c *core.Core, _ *operation) error {
		if !a.ask(ctx, Question{
			Title:   "Stop " + name + "?",
			Text:    "Its tunnels close and any programs running on it end. Its disks are kept.",
			Confirm: "Stop VM",
		}) {
			return &core.DeclinedError{Action: "stop", VM: name}
		}
		return c.StopVM(ctx, name)
	})
}

// QuickStopVM is StopVM without the question, for the tray menu.
//
//wails:ignore
func (a *App) QuickStopVM(name string) (int, error) {
	return a.start(name, name, "Stop "+name, func(ctx context.Context, c *core.Core, _ *operation) error {
		return c.StopVM(ctx, name)
	})
}

const stopAllTitle = "Stop all VMs"

// StopAll asks first, then closes all tunnels and stops all running VMs.
func (a *App) StopAll() (int, error) {
	return a.start(allVMs, "", stopAllTitle, func(ctx context.Context, c *core.Core, _ *operation) error {
		results, err := c.StopAll(ctx)
		if err != nil {
			return err
		}
		failed := 0
		for _, r := range results {
			if r.Err != nil {
				failed++
			}
		}
		if failed > 0 {
			return &partialError{fmt.Sprintf("%s may still be running", count(failed, "VM"))}
		}
		return nil
	})
}

// StartTunnels opens a running VM's tunnels.
func (a *App) StartTunnels(name string) (int, error) {
	return a.start(name, name, "Open tunnels to "+name, func(ctx context.Context, c *core.Core, _ *operation) error {
		res, err := c.StartTunnels(ctx, name)
		if err != nil {
			return err
		}
		return tunnelsError(res)
	})
}

// StopTunnels closes a VM's tunnels, whichever program opened them.
func (a *App) StopTunnels(name string) (int, error) {
	return a.start(name, name, "Close tunnels to "+name, func(ctx context.Context, c *core.Core, _ *operation) error {
		return c.StopTunnels(ctx, name)
	})
}

// Cancel stops a running operation. What it has done so far stays done.
func (a *App) Cancel(id int) {
	a.change(func() {
		for _, o := range a.ops {
			if o.ID == id && o.Status == OpRunning {
				o.Cancelling = true
				o.cancel()
			}
		}
	})
}

// tunnelsError is a *partialError if any tunnel failed, or nil.
func tunnelsError(results []core.TunnelResult) error {
	failed := 0
	for _, r := range results {
		if r.Err != nil {
			failed++
		}
	}
	if failed == 0 {
		return nil
	}
	return &partialError{fmt.Sprintf("%d of %s could not be opened", failed, count(len(results), "tunnel"))}
}

func count(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
