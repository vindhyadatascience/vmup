package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestMCPCommandLine(t *testing.T) {
	home := t.TempDir()
	for _, v := range []string{"HOME", "USERPROFILE", "APPDATA", "XDG_CONFIG_HOME"} {
		t.Setenv(v, home)
	}
	t.Setenv("CODEX_HOME", "")
	for _, tc := range []struct {
		args string
		code int
		want string
	}{
		{"--help", 0, "vmup mcp install"},
		{"install -h", 0, "vmup mcp install"},
		{"install", 0, "[mcp_servers.vmup]"},
		{"install gemini", 0, "settings.json"},
		{"install gemini --write", 0, "Wrote "},
		{"install --write codex", 0, "Wrote "},
		{"install --write", 2, "needs the client"},
		{"install gemini codex", 2, "one client"},
		{"install nope", 2, "unknown client"},
		{"install --nope", 2, "not defined"},
		{"nope", 2, "unknown command"},
	} {
		var stdout, stderr bytes.Buffer
		code := runMCP(strings.Fields(tc.args), &stdout, &stderr)
		out := stdout.String()
		if tc.code != 0 {
			out = stderr.String()
		}
		if code != tc.code || !strings.Contains(out, tc.want) {
			t.Errorf("mcp %s: exit %d, output %q; want %d, %q", tc.args, code, out, tc.code, tc.want)
		}
	}
}
