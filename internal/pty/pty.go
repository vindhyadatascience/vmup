// Package pty runs programs in pseudo-terminals for a terminal view elsewhere,
// such as in a web page.
//
// Output is numbered by its offset, counted in bytes from the start of the
// terminal. A view attaches, which gives it the recent output, and takes the
// rest from the Output events, using the offsets to drop what it already has
// and to notice that something is missing. In that case it attaches again.
//
// A view acknowledges what it has shown. The program is held back while the view
// is too far behind, so that a flood of output can still be interrupted.
package pty

import (
	"errors"
	"maps"
	"os/exec"
	"slices"
	"sync"
	"time"
)

const (
	// window is how much output may be on its way to the view.
	window = 512 << 10
	// stall is how long a program is held back for a view that does nothing.
	// After that the view counts as gone.
	stall = 3 * time.Second
	// gather is the pause between two events, in which output accumulates.
	gather = 5 * time.Millisecond
	// killGrace is how long a program has to end after a hangup.
	killGrace = 2 * time.Second
	// drain is how long to wait for the rest of the output once the program has
	// ended: something it started may keep the terminal open.
	drain = 500 * time.Millisecond
)

// Output is a piece of a terminal's output. An empty one says how far the
// output has got.
type Output struct {
	ID     int    `json:"id"`
	Offset int64  `json:"offset"` // of the first byte of Data
	Data   []byte `json:"data"`
}

// Replay is the recent output of a terminal.
type Replay struct {
	Offset int64 `json:"offset"` // of the first byte of Data
	// Restore sets up the terminal the way it was at Offset. It comes before
	// Data and does not count for the offsets.
	Restore []byte `json:"restore"`
	Data    []byte `json:"data"`
	// Seen is the offset up to which a view has shown the output before. The
	// terminal must not answer queries in that part a second time.
	Seen int64 `json:"seen"`
	Cols int   `json:"cols"`
	Rows int   `json:"rows"`
}

// ErrGone means there is no such terminal, or its program has ended.
var ErrGone = errors.New("this terminal has ended")

// Manager keeps the terminals. IDs are the caller's to choose.
type Manager struct {
	output func(Output)
	exited func(id, code int)

	mu    sync.Mutex
	terms map[int]*term
}

// NewManager returns a Manager that calls output with what the programs write
// and exited when one has ended, after the last of its output. For one terminal
// the calls do not overlap.
func NewManager(output func(Output), exited func(id, code int)) *Manager {
	return &Manager{output: output, exited: exited, terms: map[int]*term{}}
}

// device is the system's side of a terminal.
type device interface {
	Read([]byte) (int, error)
	Write([]byte) (int, error)
	Close() error
	resize(cols, rows int) error
	// wait waits for the program and returns its exit code. The device stays
	// open, but what is left to read comes to an end if the system allows.
	wait() int
	hangup() // tells the program that the terminal is going away
	kill()   // ends it and what it started
	busy() bool
}

type term struct {
	id      int
	dev     device
	wake    chan struct{} // there may be something to send
	acks    chan struct{} // there was an acknowledgement
	ended   chan struct{} // closed when the program has ended
	over    chan struct{} // closed when no more output will be read
	flushed chan struct{} // closed when all output has been sent

	mu         sync.Mutex
	history    history
	watched    bool  // there is a view that takes output
	tell       bool  // send even if there is nothing new
	sent       int64 // the offset up to which output went to the view
	acked      int64 // and up to which it has confirmed that, or need not
	seen       int64
	cols, rows int
	closed     bool // the device is
}

func size(cols, rows int) (int, int) {
	return min(max(cols, 2), 1000), min(max(rows, 1), 1000)
}

// Start runs cmd in a new terminal. cmd must not have been given input or
// output.
func (m *Manager) Start(id int, cmd *exec.Cmd, cols, rows int) error {
	cols, rows = size(cols, rows)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.terms[id] != nil {
		return errors.New("there is a terminal with this ID")
	}
	dev, err := open(cmd, cols, rows)
	if err != nil {
		return err
	}
	t := &term{
		id: id, dev: dev, cols: cols, rows: rows,
		wake: make(chan struct{}, 1), acks: make(chan struct{}, 1),
		ended: make(chan struct{}), over: make(chan struct{}), flushed: make(chan struct{}),
	}
	m.terms[id] = t
	read := make(chan struct{})
	go func() { defer close(read); t.read() }()
	go t.send(m.output)
	go func() {
		code := dev.wait()
		close(t.ended)
		select {
		case <-read:
		case <-time.After(drain):
		}
		t.mu.Lock()
		t.closed = true
		t.mu.Unlock()
		_ = dev.Close()
		close(t.over)
		<-t.flushed
		m.exited(id, code)
	}()
	return nil
}

func signal(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

func (t *term) read() {
	buf := make([]byte, 32<<10)
	for {
		n, err := t.dev.Read(buf)
		t.mu.Lock()
		if t.closed {
			t.mu.Unlock()
			return
		}
		t.history.write(buf[:n])
		t.mu.Unlock()
		signal(t.wake)
		if err != nil {
			return
		}
		t.holdBack()
	}
}

// holdBack returns when the view has caught up or is gone.
func (t *term) holdBack() {
	for {
		t.mu.Lock()
		behind := t.watched && t.history.end()-t.acked > window
		t.mu.Unlock()
		if !behind {
			return
		}
		select {
		case <-t.acks:
		case <-t.ended:
			return
		case <-time.After(stall):
			t.mu.Lock()
			t.watched = false
			t.mu.Unlock()
		}
	}
}

func (t *term) send(output func(Output)) {
	defer close(t.flushed)
	for last := false; !last; {
		select {
		case <-t.wake:
		case <-t.over:
			last = true
		}
		t.mu.Lock()
		out, ok := t.next()
		t.mu.Unlock()
		if ok {
			output(out)
			time.Sleep(gather)
		}
	}
}

// next returns what is to be sent now, if anything.
func (t *term) next() (Output, bool) {
	if !t.watched || t.sent == t.history.end() && !t.tell {
		return Output{}, false
	}
	t.tell = false
	offset, data := t.history.since(t.sent)
	t.sent = t.history.end()
	return Output{ID: t.id, Offset: offset, Data: data}, true
}

func (m *Manager) get(id int) (*term, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t := m.terms[id]; t != nil {
		return t, nil
	}
	return nil, ErrGone
}

// Attach returns the recent output of a terminal, whose program may have ended,
// and has what follows sent.
func (m *Manager) Attach(id int) (Replay, error) {
	t, err := m.get(id)
	if err != nil {
		return Replay{}, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	r := Replay{Seen: t.seen, Restore: t.history.before.restore(), Cols: t.cols, Rows: t.rows}
	r.Offset, r.Data = t.history.since(0)
	if !t.watched {
		t.watched, t.sent = true, t.history.end()
	}
	t.acked = t.history.end()
	signal(t.acks)
	if t.history.now.fullScreen() && !t.closed {
		// What it drew for another size, or before the history begins, may not
		// add up to its screen. Programs draw all of it when the size changes.
		_ = t.dev.resize(t.cols, max(t.rows-1, 1))
		time.AfterFunc(50*time.Millisecond, func() {
			t.mu.Lock()
			defer t.mu.Unlock()
			if !t.closed {
				_ = t.dev.resize(t.cols, t.rows)
			}
		})
	}
	return r, nil
}

// Ack confirms that the view has shown the output up to offset.
func (m *Manager) Ack(id int, offset int64) {
	if t, err := m.get(id); err == nil {
		t.mu.Lock()
		defer t.mu.Unlock()
		t.confirm(offset)
		t.revive()
		signal(t.acks)
	}
}

// Detach is a last Ack: the view is gone.
func (m *Manager) Detach(id int, offset int64) {
	if t, err := m.get(id); err == nil {
		t.mu.Lock()
		defer t.mu.Unlock()
		t.confirm(offset)
		t.watched = false
		signal(t.acks)
	}
}

func (t *term) confirm(offset int64) {
	offset = min(offset, t.history.end())
	t.acked = max(t.acked, offset)
	t.seen = max(t.seen, offset)
}

// revive resumes sending for a view that is there after all. It learns from the
// next offset that it has missed something.
func (t *term) revive() {
	if !t.watched {
		t.watched, t.tell = true, true
		t.sent, t.acked = t.history.end(), t.history.end()
		signal(t.wake)
	}
}

// Input types data. It may block while the program does not read.
func (m *Manager) Input(id int, data []byte) error {
	t, err := m.get(id)
	if err != nil {
		return err
	}
	t.mu.Lock()
	closed := t.closed
	t.revive()
	t.mu.Unlock()
	if closed {
		return ErrGone
	}
	_, err = t.dev.Write(data)
	return err
}

// Resize changes the size of a terminal.
func (m *Manager) Resize(id, cols, rows int) error {
	t, err := m.get(id)
	if err != nil {
		return err
	}
	cols, rows = size(cols, rows)
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed || t.cols == cols && t.rows == rows {
		return nil
	}
	t.cols, t.rows = cols, rows
	return t.dev.resize(cols, rows)
}

// Busy reports whether the program, a shell, is running another one in the
// foreground. It is always false on Windows, which cannot tell.
func (m *Manager) Busy(id int) bool {
	t, err := m.get(id)
	if err != nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return !t.closed && t.dev.busy()
}

// Close forgets a terminal and ends its program.
func (m *Manager) Close(id int) {
	m.mu.Lock()
	t := m.terms[id]
	delete(m.terms, id)
	m.mu.Unlock()
	if t != nil {
		go end(t)
	}
}

// CloseAll closes all terminals and waits for their programs to end, for grace
// at most before it kills them.
func (m *Manager) CloseAll(grace time.Duration) {
	m.mu.Lock()
	all := slices.Collect(maps.Values(m.terms))
	clear(m.terms)
	m.mu.Unlock()
	var wg sync.WaitGroup
	for _, t := range all {
		wg.Go(func() { endWithin(t, grace) })
	}
	wg.Wait()
}

func end(t *term) { endWithin(t, killGrace) }

func endWithin(t *term, grace time.Duration) {
	act := func(f func()) {
		t.mu.Lock()
		defer t.mu.Unlock()
		select {
		case <-t.ended: // the process ID may be another's by now
		default:
			f()
		}
	}
	act(t.dev.hangup)
	select {
	case <-t.ended:
	case <-time.After(grace):
		act(t.dev.kill)
	}
}
