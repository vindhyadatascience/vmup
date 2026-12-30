package desktop

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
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
	ID   int    `json:"id"`
	VM   string `json:"vm,omitempty"`   // empty if it is not about one VM
	Disk string `json:"disk,omitempty"` // likewise
	// Copies is set if it copies files, during which the VM can still be used.
	Copies   bool      `json:"copies"`
	Progress *Progress `json:"progress,omitempty"`
	// Login is which login this is, or empty if it is something else.
	Login      core.AuthKind `json:"login,omitempty"`
	Title      string        `json:"title"`
	Status     OpStatus      `json:"status"`
	Cancelling bool          `json:"cancelling"`
	// Message is why it failed or what did not work.
	Message string `json:"message,omitempty"`
	// NeedsLogin is the login that is missing, if that is why it failed.
	NeedsLogin core.AuthKind `json:"needsLogin,omitempty"`
	CanRetry   bool          `json:"canRetry"`        // Retry runs it again
	Started    int64         `json:"started"`         // Unix milliseconds
	Ended      int64         `json:"ended,omitempty"` // likewise

	asking bool // it has done nothing yet and waits for an answer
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

// Progress is how far an operation has got with what it is copying.
type Progress struct {
	Percent int    `json:"percent"` // of the current file
	File    string `json:"file"`
	Detail  string `json:"detail"` // the size, speed and time left
}

type runFunc = func(ctx context.Context, c *core.Core, o *operation) error

type operation struct {
	Op
	target target
	run    runFunc
	cancel context.CancelFunc
	lines  []Line
	redraw bool // the next line replaces the last one
}

// target is what an operation works on, and so what no other may touch
// meanwhile.
type target struct {
	vm, disk string // either may be empty
	all      bool   // every VM and disk
	login    bool   // the logins only

	// A copy leaves the VM as it is, so other copies may run beside it, and so
	// may operations on tunnels alone.
	copies, tunnels bool
}

// conflicts reports whether operations on t and other may not run at once.
func (t target) conflicts(other target) bool {
	switch {
	case t.login || other.login:
		return t.login && other.login
	case t.all || other.all:
		return true
	case t.disk != "" && t.disk == other.disk:
		return true
	case t.vm == "" || t.vm != other.vm:
		return false
	}
	beside := func(a, b target) bool { return a.copies && (b.copies || b.tunnels) }
	return !beside(t, other) && !beside(other, t)
}

// partialError means an operation finished, but not all of it worked.
type partialError struct{ msg string }

func (e *partialError) Error() string { return e.msg }

// start runs fn in the background as an operation and returns its ID. fn gets a
// Core of its own, whose events go to the operation's log and whose questions
// end with it.
func (a *App) start(on target, title string, fn runFunc) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.ctx.Err() != nil {
		return 0, errors.New("vmup is quitting")
	}
	for _, o := range a.ops {
		if o.Status == OpRunning && o.target.conflicts(on) {
			return 0, fmt.Errorf("%q is still running: wait for it or cancel it first", o.Title)
		}
	}
	a.nextID++
	ctx, cancel := context.WithCancel(a.ctx)
	o := &operation{
		Op: Op{ID: a.nextID, VM: on.vm, Disk: on.disk, Copies: on.copies,
			Title: title, Status: OpRunning, Started: time.Now().UnixMilli()},
		target: on,
		run:    fn,
		cancel: cancel,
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
		DataRoot:   a.core.DataRoot,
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
			if on.login || err != nil {
				a.checkPreflight() // the login may have expired
			}
			a.readAll()
		}
		a.change(func() { o.finish(ctx, err) })
	}()
	a.publish()
	return o.ID, nil
}

func (o *operation) finish(ctx context.Context, err error) {
	o.Ended = time.Now().UnixMilli()
	o.Cancelling = false
	o.Progress = nil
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
	o.CanRetry = o.Status == OpFailed || o.Status == OpPartial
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
	if out, ok := e.(core.Output); ok && o.Copies {
		if p := parseProgress(out.Line); p != nil {
			a.change(func() { o.Progress = p })
		}
	}
}

// scp's progress meter: name, percentage, amount, speed, time.
var meter = regexp.MustCompile(`^(.*?)\s+(\d{1,3})%\s+(\S+)\s+(\S+/s)\s*(.*?)\s*$`)

func parseProgress(line string) *Progress {
	m := meter.FindStringSubmatch(line)
	if m == nil {
		return nil
	}
	percent, _ := strconv.Atoi(m[2])
	detail := m[3] + ", " + m[4]
	if m[5] != "" {
		detail += ", " + m[5]
	}
	return &Progress{Percent: min(percent, 100), File: m[1], Detail: detail}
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
	return a.start(target{vm: name}, "Start "+name, func(ctx context.Context, c *core.Core, _ *operation) error {
		res, err := c.StartVM(ctx, name)
		if err != nil {
			return err
		}
		return tunnelsError(res.Tunnels)
	})
}

// StopVM asks first, then closes a VM's tunnels and stops it.
func (a *App) StopVM(name string) (int, error) {
	return a.start(target{vm: name}, "Stop "+name, func(ctx context.Context, c *core.Core, _ *operation) error {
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

const stopAllTitle = "Stop all VMs"

// StopAll asks first, then closes all tunnels and stops all running VMs.
func (a *App) StopAll() (int, error) {
	return a.start(target{all: true}, stopAllTitle, func(ctx context.Context, c *core.Core, _ *operation) error {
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
	return a.start(target{vm: name, tunnels: true}, "Open tunnels to "+name, func(ctx context.Context, c *core.Core, _ *operation) error {
		res, err := c.StartTunnels(ctx, name)
		if err != nil {
			return err
		}
		return tunnelsError(res)
	})
}

// StopTunnels closes a VM's tunnels, whichever program opened them.
func (a *App) StopTunnels(name string) (int, error) {
	return a.start(target{vm: name, tunnels: true}, "Close tunnels to "+name, func(ctx context.Context, c *core.Core, _ *operation) error {
		return c.StopTunnels(ctx, name)
	})
}

// StartTunnel opens one of a running VM's tunnels, by its local port.
//
//wails:ignore
func (a *App) StartTunnel(name, local string) (int, error) {
	return a.start(target{vm: name, tunnels: true}, "Open tunnel "+local+" to "+name, func(ctx context.Context, c *core.Core, _ *operation) error {
		res, err := c.StartTunnel(ctx, name, local)
		if err != nil {
			return err
		}
		return res.Err
	})
}

// StopTunnel closes one of a VM's tunnels, by its local port, whichever program
// opened it.
//
//wails:ignore
func (a *App) StopTunnel(name, local string) (int, error) {
	return a.start(target{vm: name, tunnels: true}, "Close tunnel "+local+" to "+name, func(ctx context.Context, c *core.Core, _ *operation) error {
		return c.StopTunnel(ctx, name, local)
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

// Retry runs an operation that failed again and returns the new one's ID.
func (a *App) Retry(id int) (int, error) {
	a.mu.Lock()
	i := slices.IndexFunc(a.ops, func(o *operation) bool { return o.ID == id && o.CanRetry })
	if i < 0 {
		a.mu.Unlock()
		return 0, errors.New("there is nothing to try again")
	}
	o := a.ops[i]
	a.mu.Unlock()
	return a.start(o.target, o.Title, o.run)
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
