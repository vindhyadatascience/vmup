package terminal

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"
)

// fake is a Launcher on a pretend computer that records what it runs.
type fake struct {
	*Launcher
	calls [][]string
	fail  string // programs of this name fail to run
}

// newFake has the given commands in PATH, as /bin/<name>, and files.
func newFake(t *testing.T, goos string, installed ...string) *fake {
	f := &fake{}
	call := func(name string, args ...string) error {
		f.calls = append(f.calls, append([]string{name}, args...))
		if name == f.fail {
			return errors.New("failed")
		}
		return nil
	}
	env := map[string]string{"SHELL": "/bin/zsh", "PATH": "/it's/bin:/bin", "HTTPS_PROXY": "http://user:secret@proxy"}
	f.Launcher = &Launcher{
		goos: goos, home: t.TempDir(), tmp: t.TempDir(),
		getenv: func(name string) string { return env[name] },
		look: func(name string) (string, error) {
			if slices.Contains(installed, name) {
				return "/bin/" + name, nil
			}
			return "", exec.ErrNotFound
		},
		exists: func(path string) bool { return slices.Contains(installed, path) },
		run:    func(_ context.Context, name string, args ...string) error { return call(name, args...) },
		start:  call,
	}
	return f
}

// open opens ssh in a terminal and returns the one command that ran.
func (f *fake) open(t *testing.T, id string) []string {
	t.Helper()
	f.calls = nil
	if _, err := f.Open(context.Background(), id, ssh()); err != nil {
		t.Fatalf("%s: %v", id, err)
	}
	if len(f.calls) != 1 {
		t.Fatalf("%s: calls %q", id, f.calls)
	}
	return f.calls[0]
}

func ssh() *exec.Cmd {
	return &exec.Cmd{Path: "/opt/it's/gcloud", Args: []string{"gcloud", "ssh", "a b", "$(id)"}}
}

const quoted = `'/opt/it'\''s/gcloud' 'ssh' 'a b' '$(id)'`

const (
	macGhostty  = "/Applications/Ghostty.app"
	macTerminal = "/System/Applications/Utilities/Terminal.app"
	macITerm    = "/Applications/iTerm.app"
	macWarp     = "/Applications/Warp.app"
)

func TestInstalled(t *testing.T) {
	for _, c := range []struct {
		goos      string
		installed []string
		want      string
	}{
		{"darwin", []string{macTerminal}, "terminal"},
		// Ghostty is the automatic choice, and otherwise the system's own.
		{"darwin", []string{macTerminal, macITerm, macGhostty}, "ghostty terminal iterm2"},
		{"darwin", []string{macTerminal, "/Applications/WezTerm.app/Contents/MacOS/wezterm", "kitty", "alacritty", macWarp},
			"terminal wezterm kitty alacritty warp"},
		{"darwin", []string{"xterm", "ghostty"}, ""}, // XQuartz's; and Ghostty's command cannot open windows there
		{"linux", []string{"xterm", "foot", "gnome-terminal", "x-terminal-emulator"}, "x-terminal-emulator gnome-terminal foot xterm"},
		{"linux", []string{"konsole", "ptyxis", "wezterm", "alacritty", "kitty", "ghostty", "xfce4-terminal"},
			"ghostty ptyxis konsole xfce4-terminal kitty alacritty wezterm"},
		{"linux", nil, ""},
		{"windows", []string{"powershell.exe"}, "powershell"},
		{"windows", []string{"powershell.exe", "wt.exe", "wezterm.exe", `C:\Program Files\Alacritty\alacritty.exe`},
			"windows-terminal powershell wezterm alacritty"},
	} {
		var ids []string
		for _, term := range newFake(t, c.goos, c.installed...).Installed() {
			ids = append(ids, term.ID)
		}
		if got := strings.Join(ids, " "); got != c.want {
			t.Errorf("%s with %q: got %q, want %q", c.goos, c.installed, got, c.want)
		}
	}

	f := newFake(t, "darwin", macTerminal)
	f.home = "/Users/ann"
	f.exists = func(path string) bool { return path == "/Users/ann/Applications/Ghostty.app" }
	if got := f.Installed(); len(got) != 1 || got[0].ID != "ghostty" {
		t.Errorf("in the home directory: %v", got)
	}
}

func TestNotInstalled(t *testing.T) {
	var missing *NotInstalledError
	_, err := newFake(t, "linux", "xterm").Open(context.Background(), "kitty", ssh())
	if !errors.As(err, &missing) || !strings.Contains(err.Error(), "installed are xterm") {
		t.Errorf("got %v", err)
	}
	if _, err = newFake(t, "linux").Open(context.Background(), "", ssh()); !errors.As(err, &missing) {
		t.Errorf("got %v", err)
	}
	if _, err = newFake(t, "linux", "xterm").Open(context.Background(), "", &exec.Cmd{Err: exec.ErrNotFound}); !errors.Is(err, exec.ErrNotFound) {
		t.Errorf("a command that does not exist: %v", err)
	}
}

func TestArguments(t *testing.T) {
	for _, c := range []struct{ goos, id, bin, before string }{
		{"darwin", "wezterm", "wezterm", "start --"},
		{"darwin", "kitty", "kitty", "--single-instance"},
		{"darwin", "alacritty", "alacritty", "-e"},
		{"linux", "ghostty", "ghostty", "-e"},
		{"linux", "x-terminal-emulator", "x-terminal-emulator", "-e"},
		{"linux", "gnome-terminal", "gnome-terminal", "--"},
		{"linux", "ptyxis", "ptyxis", "--new-window --"},
		{"linux", "konsole", "konsole", "-e"},
		{"linux", "xfce4-terminal", "xfce4-terminal", "-x"},
		{"linux", "kitty", "kitty", "--single-instance"},
		{"linux", "alacritty", "alacritty", "-e"},
		{"linux", "wezterm", "wezterm", "start --"},
		{"linux", "foot", "foot", ""},
		{"linux", "xterm", "xterm", "-e"},
		{"windows", "windows-terminal", "wt.exe", "-w -1 new-tab"},
		{"windows", "wezterm", "wezterm.exe", "start --"},
		{"windows", "alacritty", "alacritty.exe", "-e"},
	} {
		f := newFake(t, c.goos, c.bin)
		want := append([]string{"/bin/" + c.bin}, strings.Fields(c.before)...)
		if c.goos == "windows" {
			want = append(want, powerShellArgv(ssh())...)
		} else {
			want = append(want, "/bin/zsh", "-l", "-c", f.script(ssh()))
		}
		if got := f.open(t, c.id); !slices.Equal(got, want) {
			t.Errorf("%s on %s:\n got %q\nwant %q", c.id, c.goos, got, want)
		}
	}
}

func TestScript(t *testing.T) {
	f := newFake(t, "linux")
	script := f.script(ssh())
	if !strings.HasPrefix(script, `export PATH='/it'\''s/bin:/bin'; `+quoted+"; ") {
		t.Errorf("script %s", script)
	}
	if strings.Contains(script, "secret") {
		t.Error("the script shows the proxy's password")
	}
	f.getenv = func(string) string { return "/usr/bin/fish" }
	if got := f.shellArgv(ssh())[0]; got != "/bin/sh" {
		t.Errorf("runs in %s", got)
	}
}

func TestScriptRuns(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no POSIX shell")
	}
	f := newFake(t, "darwin")
	f.getenv = os.Getenv
	awkward := []string{"it's", `a "b" \c`, "$(id) `id` $HOME", "", "two\nlines", "*", "~", "=x", "!!"}
	cmd := exec.Command("/bin/sh", append([]string{"-c", `printf '%s|' "$@"; exit 3`, "sh"}, awkward...)...)
	want := strings.Join(awkward, "|") + "|\n[Ended with status 3. Press Return to close.] "

	for _, shell := range []string{"/bin/sh", "/bin/bash", "/bin/zsh"} {
		if _, err := os.Stat(shell); err != nil {
			continue
		}
		if out, err := exec.Command(shell, "-c", f.script(cmd)).Output(); string(out) != want {
			t.Errorf("%s: %v, got %q", shell, err, out)
		}
	}

	other := filepath.Join(t.TempDir(), "it's")
	if err := os.WriteFile(other, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := f.scriptFile(cmd, other)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(file).Output(); !strings.HasSuffix(string(out), want) {
		t.Errorf("file: %v, got %q", err, out)
	}
	for _, path := range []string{file, other} {
		if _, err := os.Stat(path); err == nil {
			t.Errorf("%s is still there", path)
		}
	}
}

func TestGhosttyOnMac(t *testing.T) {
	f := newFake(t, "darwin", macGhostty, macTerminal)
	shell := f.shellArgv(ssh())
	if got, want := f.open(t, ""), []string{"osascript", "-e", ghosttyScript, quoteAll(shell)}; !slices.Equal(got, want) {
		t.Errorf("got %q\nwant %q", got, want)
	}

	// It may be too old, or vmup not allowed to control it.
	f.calls, f.fail = nil, "osascript"
	if _, err := f.Open(context.Background(), "ghostty", ssh()); err != nil {
		t.Fatal(err)
	}
	got := f.calls[len(f.calls)-1]
	if len(f.calls) != 2 || !slices.Equal(got[:3], []string{"open", "-na", macGhostty}) || !slices.Equal(got[len(got)-5:], append([]string{"-e"}, shell...)) {
		t.Errorf("got %q", f.calls)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestTerminalOnMac(t *testing.T) {
	f := newFake(t, "darwin", macTerminal)
	got := f.open(t, "")
	if !slices.Equal(got[:3], []string{"open", "-a", macTerminal}) || !strings.Contains(readFile(t, got[3]), quoted) {
		t.Errorf("got %q", got)
	}

	f.fail = "open"
	if _, err := f.Open(context.Background(), "", ssh()); err == nil || !strings.Contains(err.Error(), "could not open Terminal") {
		t.Errorf("got %v", err)
	}
	if left, _ := os.ReadDir(f.tmp); len(left) != 1 { // the first one
		t.Errorf("files left behind: %v", left)
	}
}

func TestITerm(t *testing.T) {
	f := newFake(t, "darwin", macITerm)
	got := f.open(t, "iterm2")
	file, ok := strings.CutPrefix(got[len(got)-1], "exec /bin/sh '")
	if got[0] != "osascript" || !ok || !strings.Contains(readFile(t, strings.TrimSuffix(file, "'")), quoted) {
		t.Errorf("got %q", got)
	}

	f.calls, f.fail = nil, "osascript"
	if _, err := f.Open(context.Background(), "iterm2", ssh()); err != nil || !slices.Equal(f.calls[1][:3], []string{"open", "-a", macITerm}) {
		t.Errorf("%v, got %q", err, f.calls)
	}
}

func TestWarp(t *testing.T) {
	f := newFake(t, "darwin", macWarp)
	got := f.open(t, "warp")
	name, ok := strings.CutPrefix(got[len(got)-1], "warp://tab_config/")
	name, isWindow := strings.CutSuffix(name, "?new_window=true")
	if !ok || !isWindow {
		t.Fatalf("got %q", got)
	}
	config := readFile(t, filepath.Join(f.home, ".warp", "tab_configs", name+".toml"))
	files, _ := filepath.Glob(filepath.Join(f.tmp, "*"))
	if len(files) != 1 || !strings.Contains(config, `commands = ["/bin/sh '`+files[0]+`'"]`) {
		t.Fatalf("files %q, configuration:\n%s", files, config)
	}
	if script := readFile(t, files[0]); !strings.Contains(script, quoted) || !strings.Contains(script, name+".toml'") {
		t.Errorf("script:\n%s", script)
	}
}

func TestPowerShell(t *testing.T) {
	cmd := &exec.Cmd{Path: `C:\it's\gcloud.cmd`, Args: []string{"gcloud", "ssh", `a;b "c" ’é`}}
	args := powerShellArgv(cmd)
	code, err := base64.StdEncoding.DecodeString(args[len(args)-1])
	if err != nil {
		t.Fatal(err)
	}
	var units []uint16
	for i := 0; i < len(code); i += 2 {
		units = append(units, binary.LittleEndian.Uint16(code[i:]))
	}
	if got, want := string(utf16.Decode(units)), `& 'C:\it''s\gcloud.cmd' 'ssh' 'a;b "c" ’’é'`; got != want {
		t.Errorf("got %s\nwant %s", got, want)
	}

	f := newFake(t, "windows", "powershell.exe")
	if got, want := f.open(t, ""), append([]string{"cmd.exe", "/c", "start", "vmup SSH"}, powerShellArgv(ssh())...); !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
}
