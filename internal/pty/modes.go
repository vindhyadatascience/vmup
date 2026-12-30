package pty

// Modes tells a view, which writes all output to it too, the modes that the
// program in the terminal has switched on, for views that cannot tell themselves.
type Modes struct{ m modes }

func (m *Modes) Write(p []byte) (int, error) {
	m.m.feed(p)
	return len(p), nil
}

// On reports whether the private mode n, such as 1000 for the mouse, is on, and
// whether a program has set it at all.
func (m *Modes) On(n int) (on, set bool) {
	on, set = m.m.private[n]
	return on, set
}

// FullScreen reports whether a program has the alternate screen.
func (m *Modes) FullScreen() bool { return m.m.fullScreen() }

// Between reports whether the output so far ends with neither half a character
// nor half an escape sequence, so that something else can be written after it.
func (m *Modes) Between() bool { return m.m.state == inText }
