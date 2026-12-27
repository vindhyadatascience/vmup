//go:build !linux || desktop

package main

import "testing"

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
