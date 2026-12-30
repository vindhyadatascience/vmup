//go:build !linux || desktop

package main

import (
	"bytes"
	"testing"

	"github.com/vindhyadatascience/vmup/internal/core"
	"github.com/vindhyadatascience/vmup/internal/desktop"
	"github.com/vindhyadatascience/vmup/internal/pty"
)

func TestFixReply(t *testing.T) {
	for in, want := range map[string]string{
		"\x1bP1$r\x1b[>4;2m\x1b\\": "\x1b[>4;2m",
		"\x1bP1$r\x1b[>4m\x1b\\":   "\x1b[>4m",
		"\x1bP1$r0 q\x1b\\":        "\x1bP1$r0 q\x1b\\",
		"\x1b[?1;0c":               "\x1b[?1;0c",
	} {
		if got := fixReply(in); got != want {
			t.Errorf("fixReply(%q) = %q, want %q", in, got, want)
		}
	}
}

// What a program said while the window was closed must not keep it blank.
func TestBacklogIsWrittenOverFrames(t *testing.T) {
	s, _ := pressScreen(t)
	s.svc = desktop.New(&core.Core{}, "", desktop.Hooks{})
	v := &termView{id: 7, svc: s.svc, send: func(string) {}, resize: func(int, int) {}}
	if err := s.buildTerminal(v); err != nil {
		t.Fatal(err)
	}
	s.terms[7] = v
	var end int64
	for _, size := range []int{300 << 10, 10, 200 << 10} {
		s.output(pty.Output{ID: 7, Offset: end, Data: bytes.Repeat([]byte("0123456789\r\n"), size/12)})
		end += int64(size / 12 * 12)
	}
	s.ui.Flush()
	if v.offset == 0 || v.offset == end || len(s.backlog) == 0 {
		t.Errorf("after a frame %d of %d bytes are written", v.offset, end)
	}
	frames := 1
	for ; len(s.backlog) > 0 && frames < 10000; frames++ {
		s.ui.Flush()
	}
	if v.offset != end {
		t.Errorf("after %d frames %d of %d bytes are written", frames, v.offset, end)
	}
}
