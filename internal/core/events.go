package core

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

// Event is a progress report from a running operation. String returns it as a
// line for a log.
type Event interface{ String() string }

// Step says what an operation is doing or has just done. VM and Disk, here and
// in the other events, name what it concerns; either may be empty.
type Step struct {
	VM   string
	Disk string
	Text string
}

// Warning is a problem the operation carried on past.
type Warning struct {
	VM   string
	Disk string
	Text string
}

// Output is a line of output from a tool the operation runs.
type Output struct {
	VM   string
	Disk string
	Line string
	// Replace means the line overwrites the previous one, as a progress meter
	// redrawing itself does.
	Replace bool
}

// WaitingForSSH is sent before each new attempt to reach a VM.
type WaitingForSSH struct {
	VM      string
	Attempt int
	Elapsed time.Duration
}

// TunnelStarted says a tunnel is up.
type TunnelStarted struct{ VM, Local, Remote string }

// TunnelFailed says a tunnel could not be started.
type TunnelFailed struct {
	VM, Local, Remote string
	Err               error
}

func (e Step) String() string    { return e.Text }
func (e Warning) String() string { return "Warning: " + e.Text }
func (e Output) String() string  { return e.Line }

func (e WaitingForSSH) String() string {
	return fmt.Sprintf("  SSH not ready yet (attempt %d, %.0fs elapsed), retrying...", e.Attempt, e.Elapsed.Seconds())
}

func (e TunnelStarted) String() string {
	return fmt.Sprintf("Tunnel %s:%s started", e.Local, e.Remote)
}

func (e TunnelFailed) String() string {
	return fmt.Sprintf("Warning: tunnel %s:%s failed: %v", e.Local, e.Remote, e.Err)
}

// Action is something Confirm is asked about.
type Action string

const (
	ActionCreate  Action = "create"
	ActionUpdate  Action = "update"
	ActionDestroy Action = "destroy"
	ActionStopAll Action = "stop all"

	ActionCreateDisk Action = "create disk"
	ActionResizeDisk Action = "resize disk"
	ActionDeleteDisk Action = "delete disk"
	ActionFormatDisk Action = "format disk"

	ActionSwitchData Action = "switch data directory"
	ActionMoveData   Action = "move data directory"
)

// Question is put to Core.Confirm.
type Question struct {
	Action   Action
	VM       string    // empty for ActionStopAll, the data directory and most disk actions
	Disk     string    // for the disk actions
	Plan     *VMPlan   // what will change, for ActionCreate and ActionUpdate
	DiskPlan *DiskPlan // what will change, for ActionCreateDisk and ActionResizeDisk
	Text     string    // the question, ready to show
}

// LineWriter splits a tool's output into lines. It is safe for concurrent use,
// so it can serve as both stdout and stderr.
type LineWriter struct {
	mu   sync.Mutex
	buf  string
	emit func(line string, replace bool)
}

// NewLineWriter returns a LineWriter calling emit for each line. replace is set
// for lines that ended in a lone carriage return, as progress meters redraw.
func NewLineWriter(emit func(line string, replace bool)) *LineWriter {
	return &LineWriter{emit: emit}
}

func (w *LineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf += string(p)
	for {
		idx := strings.IndexAny(w.buf, "\r\n")
		if idx == -1 {
			return len(p), nil
		}
		line := w.buf[:idx]
		// \r\n is an ordinary line break, not a redraw.
		replace := w.buf[idx] == '\r'
		if replace && idx+1 < len(w.buf) && w.buf[idx+1] == '\n' {
			idx++
			replace = false
		}
		w.buf = w.buf[idx+1:]
		w.emit(line, replace)
	}
}

// Flush emits an unfinished last line.
func (w *LineWriter) Flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.buf != "" {
		w.emit(w.buf, false)
		w.buf = ""
	}
}
