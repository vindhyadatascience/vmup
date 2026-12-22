//go:build !windows

package pty

import (
	"bytes"
	"errors"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// view is a view of one terminal, done the way the user interface does it.
type view struct {
	t    *testing.T
	m    *Manager
	outs chan Output
	exit chan int

	mu     sync.Mutex
	screen bytes.Buffer
	next   int64
	gaps   int
}

func start(t *testing.T, script string) *view {
	t.Helper()
	v := &view{t: t, outs: make(chan Output, 10000), exit: make(chan int, 1)}
	v.m = NewManager(func(o Output) { v.outs <- o }, func(_, code int) { v.exit <- code })
	t.Cleanup(func() { v.m.CloseAll(100 * time.Millisecond) })
	if err := v.m.Start(1, exec.Command("/bin/sh", "-c", script), 80, 24); err != nil {
		t.Fatal(err)
	}
	return v
}

func (v *view) attach() Replay {
	v.t.Helper()
	r, err := v.m.Attach(1)
	if err != nil {
		v.t.Fatal(err)
	}
	v.screen.Reset()
	v.screen.Write(r.Data)
	v.next = r.Offset + int64(len(r.Data))
	return r
}

func (v *view) show(o Output) {
	switch end := o.Offset + int64(len(o.Data)); {
	case o.Offset > v.next:
		v.gaps++
		v.attach()
	case end > v.next:
		v.screen.Write(o.Data[v.next-o.Offset:])
		v.next = end
	}
}

func (v *view) waitFor(text string) {
	v.t.Helper()
	for timeout := time.After(10 * time.Second); !strings.Contains(v.screen.String(), text); {
		select {
		case o := <-v.outs:
			v.show(o)
			v.m.Ack(1, v.next)
		case <-timeout:
			v.t.Fatalf("no %q in %q", text, tail(v.screen.String()))
		}
	}
}

func tail(s string) string { return s[max(0, len(s)-500):] }

func (v *view) input(s string) {
	v.t.Helper()
	if err := v.m.Input(1, []byte(s)); err != nil {
		v.t.Fatal(err)
	}
}

func (v *view) waitExit(want int) {
	v.t.Helper()
	select {
	case code := <-v.exit:
		if code != want {
			v.t.Errorf("exit code %d, want %d", code, want)
		}
	case <-time.After(10 * time.Second):
		v.t.Fatal("it does not end")
	}
}

func TestTerminal(t *testing.T) {
	v := start(t, `test -t 0 && test -t 1 && echo ready; read a; echo "got $a"; stty size; read b; stty size; exit 3`)
	v.attach()
	v.waitFor("ready")
	v.input("häl lo\r")
	v.waitFor("got häl lo")
	v.waitFor("24 80")
	if err := v.m.Resize(1, 100, 30); err != nil {
		t.Fatal(err)
	}
	v.input("\r")
	v.waitFor("30 100")
	v.waitExit(3)

	// It can still be looked at, but not used.
	if r := v.attach(); !strings.Contains(string(r.Data), "30 100") || r.Cols != 100 || r.Rows != 30 {
		t.Errorf("%+v", r)
	}
	if err := v.m.Input(1, []byte("x")); !errors.Is(err, ErrGone) {
		t.Errorf("input: %v", err)
	}
	v.m.Close(1)
	if _, err := v.m.Attach(1); !errors.Is(err, ErrGone) {
		t.Errorf("attach: %v", err)
	}
}

func TestReattach(t *testing.T) {
	v := start(t, `echo one; read a; echo two; read a; echo three; read a`)
	v.attach()
	v.waitFor("one")
	seen := v.next
	v.input("\r")
	v.m.Detach(1, seen) // before it has shown the answer
	time.Sleep(200 * time.Millisecond)

	r := v.attach()
	if got := string(r.Data); !strings.Contains(got, "one") || !strings.Contains(got, "two") {
		t.Errorf("replay %q", got)
	}
	if r.Seen != seen {
		t.Errorf("seen %d, want %d", r.Seen, seen)
	}
	v.input("\r")
	v.waitFor("three")
}

// The output of a program that writes without end stays close to the view, and
// goes on without one.
func TestFlowControl(t *testing.T) {
	v := start(t, `yes 0123456789012345678901234567890123456789; echo`)
	v.attach()
	time.Sleep(time.Second)
	sent := int64(0)
	for len(v.outs) > 0 {
		sent += int64(len((<-v.outs).Data))
	}
	if sent == 0 || sent > window+64<<10 {
		t.Errorf("%d bytes were sent without an acknowledgement", sent)
	}
	end := func() int64 {
		tm, _ := v.m.get(1)
		tm.mu.Lock()
		defer tm.mu.Unlock()
		return tm.history.end()
	}
	before := end()
	v.m.Detach(1, 0)
	time.Sleep(300 * time.Millisecond)
	if after := end(); after < before+window {
		t.Errorf("without a view it wrote only %d bytes", after-before)
	}

	// The view was there after all, and finds out that it has missed something.
	v.m.Ack(1, v.next)
	v.input("\x03")
	for deadline := time.After(10 * time.Second); ; {
		select {
		case o := <-v.outs:
			v.show(o)
			v.m.Ack(1, v.next)
			continue
		case <-v.exit:
		case <-deadline:
			t.Fatal("^C did not end it")
		}
		break
	}
	if v.gaps == 0 {
		t.Error("the gap went unnoticed")
	}
}

// A view that comes back to a full-screen program has it draw everything.
func TestFullScreenRedraws(t *testing.T) {
	v := start(t, `trap 'echo "redraw $(stty size)"' WINCH; printf '\033[?1049h'; echo ready; while :; do sleep 0.02; done`)
	v.attach()
	v.waitFor("ready")
	v.attach()
	v.waitFor("redraw 24 80")
}

func TestClose(t *testing.T) {
	// Even if the hangup is ignored.
	v := start(t, `trap '' HUP; echo ready; while :; do sleep 0.05; done`)
	v.attach()
	v.waitFor("ready")
	began := time.Now()
	v.m.CloseAll(200 * time.Millisecond)
	v.waitExit(128 + int(syscall.SIGKILL))
	if took := time.Since(began); took > 3*time.Second {
		t.Errorf("it took %s", took)
	}
}

func TestBusy(t *testing.T) {
	v := start(t, `PS1='$ ' ENV= exec /bin/sh -i`)
	v.attach()
	v.waitFor("$ ")
	if v.m.Busy(1) {
		t.Error("busy at the prompt")
	}
	v.input("sleep 100\r")
	for deadline := time.Now().Add(5 * time.Second); !v.m.Busy(1); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("not busy while a program is running")
		}
	}
	v.m.Close(1) // the program in the foreground ends too
	select {
	case <-v.exit:
	case <-time.After(5 * time.Second):
		t.Error("it does not end")
	}
}

func TestStartFails(t *testing.T) {
	m := NewManager(func(Output) {}, func(int, int) {})
	if err := m.Start(1, exec.Command("/no/such/program"), 80, 24); err == nil {
		t.Error("no error")
	}
	if _, err := m.Attach(1); !errors.Is(err, ErrGone) {
		t.Errorf("it is there: %v", err)
	}
}
