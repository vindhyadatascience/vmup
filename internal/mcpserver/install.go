package mcpserver

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
)

// Client is an AI assistant that can be set up to use the server.
type Client struct {
	ID   string // what the user calls it on the command line
	Name string

	snippet func(exe string) string // the configuration to add
	where   func() (string, error)  // the file it goes into, or nil if it is a command to run
	write   func(exe string) (string, error)
}

// toolTimeout is how long clients are told to wait for a tool. Creating a VM
// takes minutes, and some give up after one by default.
const toolTimeout = 1800 // seconds

// Clients are the assistants vmup knows how to set up. Their formats are
// documented at:
//
//   - Claude Desktop: https://modelcontextprotocol.io/docs/develop/connect-local-servers
//   - Claude Code: https://code.claude.com/docs/en/mcp
//   - Codex CLI: https://developers.openai.com/codex/mcp
//   - Gemini CLI: https://github.com/google-gemini/gemini-cli/blob/main/docs/tools/mcp-server.md
var Clients = []Client{
	{ID: "claude-desktop", Name: "Claude Desktop",
		snippet: func(exe string) string { return jsonSnippet(desktopEntry(exe)) },
		where:   desktopPath,
		write:   func(exe string) (string, error) { return writeJSON(desktopPath, desktopEntry(exe)) }},
	{ID: "claude-code", Name: "Claude Code",
		snippet: func(exe string) string {
			return "claude " + strings.Join(claudeCodeArgs(shellQuote(exe)), " ")
		},
		write: runClaudeCode},
	{ID: "codex", Name: "Codex CLI", snippet: codexSnippet, where: codexPath, write: writeCodex},
	{ID: "gemini", Name: "Gemini CLI",
		snippet: func(exe string) string { return jsonSnippet(geminiEntry(exe)) },
		where:   geminiPath,
		write:   func(exe string) (string, error) { return writeJSON(geminiPath, geminiEntry(exe)) }},
}

// FindClient returns the client with the given ID.
func FindClient(id string) (Client, bool) {
	for _, c := range Clients {
		if c.ID == id {
			return c, true
		}
	}
	return Client{}, false
}

// Instructions says how to set the client up by hand to run the vmup at exe.
func (c Client) Instructions(exe string) (string, error) {
	if c.where == nil {
		return fmt.Sprintf("%s: run\n\n%s\n", c.Name, c.snippet(exe)), nil
	}
	path, err := c.where()
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s: add to %s\n\n%s\n", c.Name, path, c.snippet(exe)), nil
}

// Write sets the client up to run the vmup at exe, and says what it did.
func (c Client) Write(exe string) (string, error) { return c.write(exe) }

type serverEntry struct {
	Command string            `json:"command"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env,omitempty"`
	Timeout int               `json:"timeout,omitempty"`
}

// desktopEntry includes the PATH outside Windows, where an app started from the
// desktop does not get the one of the user's shell and so would not find gcloud.
func desktopEntry(exe string) serverEntry {
	e := serverEntry{Command: exe, Args: []string{"mcp"}}
	if runtime.GOOS != "windows" {
		e.Env = map[string]string{"PATH": os.Getenv("PATH")}
	}
	return e
}

// geminiEntry includes the path of the user's Google credentials file, if they
// have set one: Gemini CLI removes variables with such names from a server's
// environment, and from what a "$NAME" in the configuration can refer to.
func geminiEntry(exe string) serverEntry {
	e := serverEntry{Command: exe, Args: []string{"mcp"}, Timeout: toolTimeout * 1000}
	const name = "GOOGLE_APPLICATION_CREDENTIALS"
	if file := os.Getenv(name); file != "" {
		e.Env = map[string]string{name: file}
	}
	return e
}

func desktopPath() (string, error) {
	dir, err := os.UserConfigDir()
	return filepath.Join(dir, "Claude", "claude_desktop_config.json"), err
}

func geminiPath() (string, error) {
	if dir := os.Getenv("GEMINI_CLI_HOME"); dir != "" { // in place of the home directory
		return filepath.Join(dir, ".gemini", "settings.json"), nil
	}
	home, err := os.UserHomeDir()
	return filepath.Join(home, ".gemini", "settings.json"), err
}

func codexPath() (string, error) {
	if dir := os.Getenv("CODEX_HOME"); dir != "" {
		return filepath.Join(dir, "config.toml"), nil
	}
	home, err := os.UserHomeDir()
	return filepath.Join(home, ".codex", "config.toml"), err
}

func jsonSnippet(e serverEntry) string {
	b, err := encodeJSON(map[string]any{"mcpServers": map[string]any{"vmup": e}})
	if err != nil {
		panic(err) // strings and numbers always encode
	}
	return strings.TrimSpace(string(b))
}

func encodeJSON(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	err := enc.Encode(v)
	return b.Bytes(), err
}

// writeJSON puts the entry into the file's mcpServers, keeping everything else.
func writeJSON(where func() (string, error), e serverEntry) (string, error) {
	path, err := where()
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	settings := map[string]json.RawMessage{}
	servers := map[string]json.RawMessage{}
	if len(bytes.TrimSpace(data)) > 0 {
		if err := json.Unmarshal(data, &settings); err != nil {
			return "", fmt.Errorf("%s is not plain JSON, so it was left alone; add the configuration by hand: %w", path, err)
		}
	}
	if raw, ok := settings["mcpServers"]; ok {
		if err := json.Unmarshal(raw, &servers); err != nil {
			return "", fmt.Errorf("%s: mcpServers is not an object: %w", path, err)
		}
	}
	// A file or entry of null leaves a nil map.
	if settings == nil {
		settings = map[string]json.RawMessage{}
	}
	if servers == nil {
		servers = map[string]json.RawMessage{}
	}
	if servers["vmup"], err = json.Marshal(e); err != nil {
		return "", err
	}
	if settings["mcpServers"], err = json.Marshal(servers); err != nil {
		return "", err
	}
	out, err := encodeJSON(settings)
	if err != nil {
		return "", err
	}
	return replaceFile(path, out)
}

// replaceFile writes a configuration file in one step, keeping its permissions
// and, next to it, the previous version.
func replaceFile(path string, data []byte) (string, error) {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	mode := fs.FileMode(0o600)
	msg := "Wrote " + path + "."
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
		old, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		backup := path + ".before-vmup"
		if err := os.WriteFile(backup, old, mode); err != nil {
			return "", err
		}
		msg = fmt.Sprintf("Updated %s. The previous version is in %s.", path, backup)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".vmup-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name()) // fails once renamed
	_, err = tmp.Write(data)
	if err := errors.Join(err, tmp.Chmod(mode), tmp.Close()); err != nil {
		return "", err
	}
	return msg, os.Rename(tmp.Name(), path)
}

// codexEnv are the variables gcloud, terraform and ssh may need. Codex passes a
// server only a few basic ones, like PATH and HOME, and those listed in its
// env_vars; it skips the ones that are not set.
var codexEnv = []string{
	"CLOUDSDK_CONFIG", "CLOUDSDK_ACTIVE_CONFIG_NAME", "CLOUDSDK_CORE_PROJECT", "CLOUDSDK_PYTHON",
	"GOOGLE_APPLICATION_CREDENTIALS", "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "SSH_AUTH_SOCK",
}

func codexSnippet(exe string) string {
	// A TOML basic string takes the escapes strconv.Quote makes of a path.
	return fmt.Sprintf("[mcp_servers.vmup]\ncommand = %s\nargs = [\"mcp\"]\nenv_vars = [\"%s\"]\ntool_timeout_sec = %d",
		strconv.Quote(exe), strings.Join(codexEnv, `", "`), toolTimeout)
}

// codexHasServer matches an existing vmup server, or servers written in a way
// that a table cannot be added to.
var codexHasServer = regexp.MustCompile(`(?m)^\s*(\[\s*mcp_servers\s*\.\s*["']?vmup["']?\s*[.\]]|mcp_servers\s*[.=])`)

func writeCodex(exe string) (string, error) {
	path, err := codexPath()
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	if bytes.Contains(data, []byte(codexSnippet(exe))) {
		return path + " is already set up.", nil
	}
	if codexHasServer.Match(data) {
		return "", fmt.Errorf("%s already configures vmup, or lists its servers inline, so it was left alone; edit it by hand", path)
	}
	text := strings.TrimRight(string(data), "\r\n")
	if text != "" {
		text += "\n\n"
	}
	return replaceFile(path, []byte(text+codexSnippet(exe)+"\n"))
}

func claudeCodeArgs(exe string) []string {
	return []string{"mcp", "add", "--scope", "user", "vmup", "--", exe, "mcp"}
}

func runClaudeCode(exe string) (string, error) {
	out, err := exec.Command("claude", claudeCodeArgs(exe)...).CombinedOutput()
	text := strings.TrimSpace(string(out))
	if errors.Is(err, exec.ErrNotFound) {
		return "", errors.New("the claude command was not found in PATH; is Claude Code installed?")
	}
	if err != nil {
		return "", fmt.Errorf("claude mcp add: %w: %s", err, text)
	}
	return text, nil
}

// shellQuote quotes a path for the user's shell if it needs it.
func shellQuote(s string) string {
	if !strings.ContainsAny(s, " \t'\"$`\\&;|<>()*?[]#~!") {
		return s
	}
	if runtime.GOOS == "windows" {
		return `"` + s + `"`
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
