package pty

import (
	"bytes"
	"slices"
	"strconv"
	"strings"
)

// keep is how much output is kept for replaying.
const keep = 1 << 20

// history is the recent output.
type history struct {
	start  int64 // the offset of buf
	buf    []byte
	before modes // at start
	now    modes // at the end
}

func (h *history) end() int64 { return h.start + int64(len(h.buf)) }

func (h *history) write(b []byte) {
	h.now.feed(b)
	h.buf = append(h.buf, b...)
	if len(h.buf) > keep+keep/4 { // not each time, since it moves the rest
		drop := len(h.buf) - keep
		h.before.feed(h.buf[:drop])
		h.start += int64(drop)
		h.buf = append(h.buf[:0], h.buf[drop:]...)
	}
}

// since returns a copy of the output from offset on, or of all there is if that
// begins later.
func (h *history) since(offset int64) (int64, []byte) {
	offset = max(offset, h.start)
	return offset, bytes.Clone(h.buf[offset-h.start:])
}

// modes follows the modes programs switch on and off, such as the alternate
// screen, so that they can be restored where the output that set them is gone.
type modes struct {
	private map[int]bool
	keypad  bool   // in application mode
	partial []byte // an escape sequence or character that is not complete
	state   parserState
}

type parserState int

const (
	inText   parserState = iota
	inChar               // a UTF-8 character
	inEscape             // after ESC
	inCSI                // ESC [
	inString             // OSC, DCS and the like, up to BEL or ST
	inStringEscape
)

// restored are the private modes worth restoring. What is missing on purpose is
// synchronized output (2026), which would hide everything until it ends.
var restored = []int{1, 6, 7, 9, 12, 25, 45, 47, 66, 1000, 1002, 1003, 1004, 1005, 1006, 1007, 1015, 1016, 1047, 1049, 2004}

// maxPartial is how much of a long string is kept. The rest can be missing: it
// only matters that it is a string.
const maxPartial = 4096

func (m *modes) feed(b []byte) {
	for len(b) > 0 {
		if m.state == inText {
			// Nearly everything is text; skip it quickly.
			i := bytes.IndexFunc(b, func(r rune) bool { return r == 0x1b || r > 0x7e })
			if i < 0 {
				return
			}
			b = b[i:]
		}
		m.next(b[0])
		b = b[1:]
	}
}

func (m *modes) next(c byte) {
	if c == 0x1b && m.state != inString {
		if m.state == inStringEscape { // the string ends without its ST
			m.partial = nil
		}
		m.state, m.partial = inEscape, append(m.partial[:0], c)
		return
	}
	if len(m.partial) < maxPartial {
		m.partial = append(m.partial, c)
	}
	switch m.state {
	case inText, inChar:
		m.char(c)
		return
	case inEscape:
		switch {
		case c == '[':
			m.state = inCSI
			return
		case strings.IndexByte("]P_^X", c) >= 0:
			m.state = inString
			return
		case c >= 0x20 && c < 0x30: // more to come, such as ESC ( B
			return
		case c == '=' || c == '>':
			m.keypad = c == '='
		case c == 'c': // reset
			m.private, m.keypad = nil, false
		}
	case inCSI:
		if c < 0x40 || c > 0x7e {
			return
		}
		m.csi(string(m.partial[2:]))
	case inString:
		if c == 0x1b {
			m.state = inStringEscape
			return
		}
		if c != 0x07 {
			return
		}
	case inStringEscape:
		// ESC \ ends it. Anything else is an escape sequence of its own.
		if c != '\\' {
			m.state, m.partial = inEscape, []byte{0x1b}
			m.next(c)
			return
		}
	}
	m.state, m.partial = inText, m.partial[:0]
}

// char follows a character that may be more than a byte long.
func (m *modes) char(c byte) {
	n := 1
	switch lead := m.partial[0]; {
	case lead >= 0xf0:
		n = 4
	case lead >= 0xe0:
		n = 3
	case lead >= 0xc0:
		n = 2
	}
	if len(m.partial) < n && (m.state == inText || c&0xc0 == 0x80) {
		m.state = inChar
		return
	}
	m.state, m.partial = inText, m.partial[:0]
}

// csi handles a control sequence, given without its ESC [.
func (m *modes) csi(seq string) {
	params, ok := strings.CutPrefix(seq, "?")
	if !ok || !strings.HasSuffix(params, "h") && !strings.HasSuffix(params, "l") {
		return
	}
	on := params[len(params)-1] == 'h'
	for p := range strings.SplitSeq(params[:len(params)-1], ";") {
		if n, err := strconv.Atoi(p); err == nil && slices.Contains(restored, n) {
			if m.private == nil {
				m.private = map[int]bool{}
			}
			m.private[n] = on
		}
	}
}

// fullScreen reports whether a program has the alternate screen.
func (m *modes) fullScreen() bool { return m.private[47] || m.private[1047] || m.private[1049] }

// restore returns the output that brings a new terminal here.
func (m *modes) restore() []byte {
	var b []byte
	for _, n := range restored {
		if on, ok := m.private[n]; ok {
			b = append(b, "\x1b[?"+strconv.Itoa(n)...)
			if on {
				b = append(b, 'h')
			} else {
				b = append(b, 'l')
			}
		}
	}
	if m.keypad {
		b = append(b, "\x1b="...)
	}
	return append(b, m.partial...)
}
