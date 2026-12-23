package mcpserver

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const exe = "/opt/my apps/vmup"

func client(t *testing.T, id string) Client {
	t.Helper()
	home := t.TempDir()
	for _, v := range []string{"HOME", "USERPROFILE", "APPDATA", "XDG_CONFIG_HOME"} {
		t.Setenv(v, home)
	}
	for _, v := range []string{"CODEX_HOME", "GEMINI_CLI_HOME", "GOOGLE_APPLICATION_CREDENTIALS"} {
		t.Setenv(v, "")
	}
	c, ok := FindClient(id)
	if !ok {
		t.Fatalf("no client %s", id)
	}
	return c
}

func seed(t *testing.T, c Client, content string) string {
	t.Helper()
	path, err := c.where()
	noErr(t, err)
	noErr(t, os.MkdirAll(filepath.Dir(path), 0o755))
	noErr(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	noErr(t, err)
	return string(b)
}

func TestWriteJSON(t *testing.T) {
	for _, id := range []string{"claude-desktop", "gemini"} {
		t.Run(id, func(t *testing.T) {
			c := client(t, id)
			_, err := c.Write(exe) // creates the file
			noErr(t, err)

			before := `{"theme": "<dark>", "mcpServers": {"other": {"command": "x"}, "vmup": {"command": "old"}}}`
			path := seed(t, c, before)
			_, err = c.Write(exe)
			noErr(t, err)
			var got struct {
				Theme      string
				MCPServers map[string]serverEntry
			}
			noErr(t, json.Unmarshal([]byte(read(t, path)), &got))
			if got.Theme != "<dark>" || got.MCPServers["other"].Command != "x" || got.MCPServers["vmup"].Command != exe {
				t.Errorf("wrote %s", read(t, path))
			}
			if read(t, path+".before-vmup") != before {
				t.Error("no backup")
			}

			commented := "{\n// mine\n}"
			seed(t, c, commented)
			if _, err := c.Write(exe); err == nil || read(t, path) != commented {
				t.Errorf("a file with comments was not left alone: %v", err)
			}
		})
	}
}

func TestWriteCodex(t *testing.T) {
	c := client(t, "codex")
	path := seed(t, c, "model = \"m\"\n\n[mcp_servers.other]\ncommand = \"x\"\n")
	for range 2 { // the second time it is already there
		_, err := c.Write(exe)
		noErr(t, err)
		want := "model = \"m\"\n\n[mcp_servers.other]\ncommand = \"x\"\n\n" + codexSnippet(exe) + "\n"
		if got := read(t, path); got != want {
			t.Errorf("got:\n%s\nwant:\n%s", got, want)
		}
	}
	for _, content := range []string{"[mcp_servers.vmup]\ncommand = \"old\"\n", "mcp_servers = {}\n"} {
		seed(t, c, content)
		if _, err := c.Write(exe); err == nil || read(t, path) != content {
			t.Errorf("%q was not left alone: %v", content, err)
		}
	}
}

func TestCodexSnippet(t *testing.T) {
	want := `[mcp_servers.vmup]
command = "/opt/my apps/vmup"
args = ["mcp"]
env_vars = ["CLOUDSDK_CONFIG", "CLOUDSDK_ACTIVE_CONFIG_NAME", "CLOUDSDK_CORE_PROJECT", "CLOUDSDK_PYTHON", ` +
		`"GOOGLE_APPLICATION_CREDENTIALS", "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "SSH_AUTH_SOCK"]
tool_timeout_sec = 1800`
	if got := codexSnippet(exe); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestGeminiEnvironment(t *testing.T) {
	c := client(t, "gemini")
	if e := geminiEntry(exe); e.Env != nil {
		t.Errorf("env without a credentials file: %v", e.Env)
	}
	home := t.TempDir()
	t.Setenv("GEMINI_CLI_HOME", home)
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", "/keys/sa.json")
	_, err := c.Write(exe)
	noErr(t, err)
	got := read(t, filepath.Join(home, ".gemini", "settings.json"))
	if !strings.Contains(got, `"GOOGLE_APPLICATION_CREDENTIALS": "/keys/sa.json"`) {
		t.Errorf("wrote %s", got)
	}
}

func TestInstructions(t *testing.T) {
	for id, want := range map[string]string{
		"claude-desktop": `"command": "/opt/my apps/vmup"`,
		"claude-code":    `claude mcp add --scope user vmup -- '/opt/my apps/vmup' mcp`,
		"codex":          `command = "/opt/my apps/vmup"`,
		"gemini":         `"timeout": 1800000`,
	} {
		if id == "claude-code" && os.PathSeparator == '\\' {
			continue // quoted differently
		}
		got, err := client(t, id).Instructions(exe)
		noErr(t, err)
		if !strings.Contains(got, want) {
			t.Errorf("%s: got %s, want %s", id, got, want)
		}
	}
}
