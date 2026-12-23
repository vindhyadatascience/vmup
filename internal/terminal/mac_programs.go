package terminal

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func (l *Launcher) macPrograms() []program {
	// inApp returns where a file of an app may be; no file means the app.
	inApp := func(app string, file ...string) []string {
		rest := filepath.Join(append([]string{app + ".app"}, file...)...)
		return []string{filepath.Join("/Applications", rest), filepath.Join(l.home, "Applications", rest)}
	}
	cli := func(app, bin string) []string { return inApp(app, "Contents", "MacOS", bin) }
	return []program{
		{Terminal: Terminal{"ghostty", "Ghostty"}, places: inApp("Ghostty"), open: openGhostty},
		{Terminal: Terminal{"terminal", "Terminal"}, open: openTerminal,
			places: []string{"/System/Applications/Utilities/Terminal.app", "/Applications/Utilities/Terminal.app"}},
		{Terminal: Terminal{"iterm2", "iTerm2"}, places: inApp("iTerm"), open: openITerm},
		{Terminal: Terminal{"wezterm", "WezTerm"}, bin: "wezterm", places: cli("WezTerm", "wezterm"), open: with("start", "--")},
		{Terminal: Terminal{"kitty", "kitty"}, bin: "kitty", places: cli("kitty", "kitty"), open: with("--single-instance")},
		{Terminal: Terminal{"alacritty", "Alacritty"}, bin: "alacritty", places: cli("Alacritty", "alacritty"), open: with("-e")},
		{Terminal: Terminal{"warp", "Warp"}, places: inApp("Warp"), open: openWarp},
	}
}

// scriptTime limits how long an app may take to do what an AppleScript says.
// The first time that includes the user answering whether vmup may control it.
const scriptTime = 30 * time.Second

// osascript runs an AppleScript, which gets args as its argv, so that nothing
// needs quoting for AppleScript.
func (l *Launcher) osascript(ctx context.Context, script string, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, scriptTime)
	defer cancel()
	return l.run(ctx, "osascript", append([]string{"-e", script}, args...)...)
}

// ghosttyScript needs Ghostty 1.3.
const ghosttyScript = `on run argv
	tell application id "com.mitchellh.ghostty"
		set cfg to new surface configuration
		set command of cfg to item 1 of argv
		new window with configuration cfg
		activate
	end tell
end run`

// openGhostty asks the running Ghostty for a window. If it is too old for that,
// or the user does not let vmup control it, a second Ghostty has to do, which
// ends with its window.
func openGhostty(l *Launcher, ctx context.Context, path string, cmd *exec.Cmd) error {
	args := l.shellArgv(cmd)
	if l.osascript(ctx, ghosttyScript, quoteAll(args)) == nil {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return l.run(ctx, "open", append([]string{"-na", path, "--args",
		"--quit-after-last-window-closed=true", "--window-save-state=never", "-e"}, args...)...)
}

// openTerminal has Terminal open a script file, which unlike an AppleScript
// needs no permission to control it.
func openTerminal(l *Launcher, ctx context.Context, path string, cmd *exec.Cmd) error {
	file, err := l.scriptFile(cmd)
	if err != nil {
		return err
	}
	return l.openFile(ctx, path, file)
}

func (l *Launcher) openFile(ctx context.Context, app, file string) error {
	err := l.run(ctx, "open", "-a", app, file)
	if err != nil {
		os.Remove(file)
	}
	return err
}

const itermScript = `on run argv
	tell application id "com.googlecode.iterm2"
		set w to (create window with default profile)
		tell current session of w to write text (item 1 of argv)
		activate
	end tell
end run`

// openITerm types a command into a new window, or else has iTerm2 open a script
// file, which it may ask about. What is typed is short since a terminal that is
// not ready yet drops the end of long lines.
func openITerm(l *Launcher, ctx context.Context, path string, cmd *exec.Cmd) error {
	file, err := l.scriptFile(cmd)
	if err != nil {
		return err
	}
	if l.osascript(ctx, itermScript, "exec /bin/sh "+quote(file)) == nil {
		return nil
	}
	return l.openFile(ctx, path, file)
}

// openWarp gives Warp a tab configuration, the only way it takes a command.
// The script it runs removes that again.
func openWarp(l *Launcher, ctx context.Context, path string, cmd *exec.Cmd) error {
	dir := filepath.Join(l.home, ".warp", "tab_configs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "vmup-*.toml")
	if err != nil {
		return err
	}
	defer f.Close()
	file, err := l.scriptFile(cmd, f.Name())
	if err != nil {
		os.Remove(f.Name())
		return err
	}
	// A JSON string is a TOML string too.
	command, _ := json.Marshal("/bin/sh " + quote(file))
	_, err = fmt.Fprintf(f, "name = \"vmup\"\n\n[[panes]]\nid = \"main\"\ntype = \"terminal\"\ncommands = [%s]\n", command)
	if err == nil {
		name := strings.TrimSuffix(filepath.Base(f.Name()), ".toml")
		err = l.run(ctx, "open", "-a", path, "warp://tab_config/"+name+"?new_window=true")
	}
	if err != nil {
		os.Remove(f.Name())
		os.Remove(file)
	}
	return err
}
