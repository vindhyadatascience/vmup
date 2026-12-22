//go:build !windows

package desktop

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// untilTerm waits for text in a terminal's output.
func (e *env) untilTerm(id int, text string) {
	e.t.Helper()
	r, err := e.AttachTerminal(id)
	if err != nil {
		e.t.Fatal(err)
	}
	got := string(r.Data)
	for timeout := time.After(10 * time.Second); !strings.Contains(got, text); {
		select {
		case out := <-e.terms:
			if out.ID == id {
				got += string(out.Data)
			}
		case <-timeout:
			e.t.Fatalf("no %q in %q", text, got)
		}
	}
}

func TestVMTerminal(t *testing.T) {
	e := setup(t)
	e.sshCommand = func(vm string) (*exec.Cmd, error) {
		return exec.Command("/bin/sh", "-c", `echo "on $1, $TERM"; read a; exit 7`, "sh", vm), nil
	}
	id, err := e.OpenVMTerminal("a")
	if err != nil {
		t.Fatal(err)
	}
	second, err := e.OpenVMTerminal("a")
	if err != nil {
		t.Fatal(err)
	}
	st := e.wait("terminals", func(st State) bool { return len(st.Terminals) == 2 })
	if got := st.Terminals[0]; got != (Terminal{ID: id, Title: "a", VM: "a", Running: true}) || st.Terminals[1].Title != "a (2)" {
		t.Errorf("%+v", st.Terminals)
	}
	e.untilTerm(id, "on a, xterm-256color")

	// Closing a connection is asked about, but not once it has ended.
	e.CloseTerminal(second)
	e.CloseTerminal(second)
	e.Answer(e.question().ID, false)
	e.wait("no question", func(st State) bool { return st.Question == nil })
	e.CloseTerminal(second)
	e.Answer(e.question().ID, true)
	e.wait("one terminal", func(st State) bool { return st.Question == nil && len(st.Terminals) == 1 })

	if err := e.TypeInTerminal(id, "\r"); err != nil {
		t.Fatal(err)
	}
	e.wait("the exit code", func(st State) bool { return !st.Terminals[0].Running && st.Terminals[0].ExitCode == 7 })
	next, err := e.ReopenTerminal(id)
	if err != nil {
		t.Fatal(err)
	}
	e.wait("the new one", func(st State) bool {
		return len(st.Terminals) == 1 && st.Terminals[0] == Terminal{ID: next, Title: "a", VM: "a", Running: true}
	})
	if _, err := e.ReopenTerminal(next); err == nil {
		t.Error("one that is running was replaced")
	}
	e.untilTerm(next, "on a")
	if err := e.TypeInTerminal(next, "\r"); err != nil {
		t.Fatal(err)
	}
	e.wait("its end", func(st State) bool { return !st.Terminals[0].Running })
	e.CloseTerminal(next)
	e.wait("no terminal", func(st State) bool { return st.Question == nil && len(st.Terminals) == 0 })
}

func TestVMTerminalOfUnknownVM(t *testing.T) {
	e := setup(t)
	_, err := e.OpenVMTerminal("nope")
	wantError(t, "unknown VM", err, "no VM named")
}

func TestShell(t *testing.T) {
	shell := filepath.Join(t.TempDir(), "myshell")
	if err := os.WriteFile(shell, []byte("#!/bin/sh\npwd\necho \"in $LANG$LC_ALL$LC_CTYPE\"\nread a\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHELL", shell)
	for _, name := range []string{"LANG", "LC_ALL", "LC_CTYPE"} {
		t.Setenv(name, "")
	}
	e := setup(t)
	id, err := e.OpenShell()
	if err != nil {
		t.Fatal(err)
	}
	e.untilTerm(id, filepath.Base(os.Getenv("HOME")))
	e.untilTerm(id, ".UTF-8")

	if e.ConfirmQuit() {
		t.Error("quits without asking")
	}
	if q := e.question(); !strings.Contains(q.Text, "A terminal is still open") {
		t.Errorf("%+v", q)
	}
	e.Stop()
	if _, err := e.AttachTerminal(id); err == nil {
		t.Error("the terminal is there after Stop")
	}
	if _, err := e.OpenShell(); err == nil {
		t.Error("a terminal opened after Stop")
	}
}

func TestOpenLink(t *testing.T) {
	e := setup(t)
	if err := e.OpenLink("https://example.com/a?b=c"); err != nil {
		t.Fatal(err)
	}
	if got := <-e.opened; got != "https://example.com/a?b=c" {
		t.Errorf("opened %s", got)
	}
	for _, link := range []string{"file:///etc/passwd", "javascript:alert(1)", "vnc://host", "https:", ""} {
		if err := e.OpenLink(link); err == nil {
			t.Errorf("%q was opened", link)
		}
	}
}
