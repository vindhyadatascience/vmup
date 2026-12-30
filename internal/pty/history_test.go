package pty

import (
	"bytes"
	"strings"
	"testing"
)

func TestModes(t *testing.T) {
	for _, tt := range []struct{ name, in, want string }{
		{"text", "hello\r\n", ""},
		{"set and reset", "\x1b[?1049h\x1b[?25l\x1b[?2004hx\x1b[?1049l", "\x1b[?25l\x1b[?1049l\x1b[?2004h"},
		{"several at once", "\x1b[?1002;1006h", "\x1b[?1002h\x1b[?1006h"},
		{"others", "\x1b[?2026h\x1b[4h\x1b[1;31m\x1b(B", ""},
		{"keypad", "\x1b=", "\x1b="},
		{"reset", "\x1b[?1h\x1b=\x1bc", ""},
		{"half a sequence", "a\x1b[?104", "\x1b[?104"},
		{"half a title", "\x1b]0;ti", "\x1b]0;ti"},
		{"title with BEL", "\x1b]0;\x07a", ""},
		{"title with ST", "\x1b]0;ti\x1b\\a", ""},
		{"title cut short", "\x1b]0;ti\x1b[?1h", "\x1b[?1h"},
		{"half a character", "a\xe2\x82", "\xe2\x82"},
		{"characters", "€é😀", ""},
		{"not UTF-8", "\xffa\xe2a\x1b[?1h", "\x1b[?1h"},
	} {
		var whole, single modes
		whole.feed([]byte(tt.in))
		for _, c := range []byte(tt.in) {
			single.feed([]byte{c})
		}
		if got := string(whole.restore()); got != tt.want {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
		if got := string(single.restore()); got != tt.want {
			t.Errorf("%s, a byte at a time: %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestModesOfView(t *testing.T) {
	var m Modes
	_, _ = m.Write([]byte("\x1b[?1049h\x1b[?1002;1006h\x1b[?1007l"))
	if on, _ := m.On(1002); !on || !m.FullScreen() || !m.Between() {
		t.Error("the mouse or the alternate screen is off")
	}
	if on, set := m.On(1007); on || !set {
		t.Errorf("1007 is %v, %v", on, set)
	}
	if _, set := m.On(1000); set {
		t.Error("1000 was never set")
	}
	_, _ = m.Write([]byte("\x1b[?10"))
	if m.Between() {
		t.Error("in the middle of a sequence")
	}
}

func TestHistory(t *testing.T) {
	var h history
	h.write([]byte("\x1b[?1049h"))
	var all bytes.Buffer
	all.WriteString("\x1b[?1049h")
	line := []byte(strings.Repeat("0123456789", 100) + "\n")
	for range 3 * keep / len(line) {
		h.write(line)
		all.Write(line)
	}
	if h.end() != int64(all.Len()) {
		t.Fatalf("ends at %d of %d", h.end(), all.Len())
	}
	offset, data := h.since(0)
	if len(data) < keep || len(data) > 2*keep || !bytes.Equal(data, all.Bytes()[offset:]) {
		t.Errorf("%d bytes from %d", len(data), offset)
	}
	if !h.before.fullScreen() || !h.now.fullScreen() {
		t.Error("the alternate screen is lost")
	}
	if offset, data = h.since(h.end() - 3); offset != h.end()-3 || string(data) != "89\n" {
		t.Errorf("%q from %d", data, offset)
	}
}

func TestBatchLine(t *testing.T) {
	got, err := batchLine(`C:\Program Files\sdk\gcloud.cmd`, []string{"ssh", "my vm", "--flag=a&b"})
	if want := `cmd.exe /d /s /c ""C:\Program Files\sdk\gcloud.cmd" "ssh" "my vm" "--flag=a&b""`; err != nil || got != want {
		t.Errorf("%s, %v", got, err)
	}
	for _, arg := range []string{`a"b`, "%PATH%", "a\nb", `a\`} {
		if _, err := batchLine("x.cmd", []string{arg}); err == nil {
			t.Errorf("%q was accepted", arg)
		}
	}
}
