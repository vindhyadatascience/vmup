package terminal

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"os/exec"
	"slices"
	"strings"
	"unicode/utf16"
)

func (l *Launcher) windowsPrograms() []program {
	programFiles := l.getenv("ProgramFiles")
	if programFiles == "" {
		programFiles = `C:\Program Files`
	}
	return []program{
		{Terminal: Terminal{"windows-terminal", "Windows Terminal"}, bin: "wt.exe", open: withPowerShell("-w", "-1", "new-tab")},
		{Terminal: Terminal{"powershell", "PowerShell"}, bin: "powershell.exe", open: openConsole},
		{Terminal: Terminal{"wezterm", "WezTerm"}, bin: "wezterm.exe", places: []string{programFiles + `\WezTerm\wezterm.exe`},
			open: withPowerShell("start", "--")},
		{Terminal: Terminal{"alacritty", "Alacritty"}, bin: "alacritty.exe", places: []string{programFiles + `\Alacritty\alacritty.exe`},
			open: withPowerShell("-e")},
	}
}

func withPowerShell(before ...string) func(*Launcher, context.Context, string, *exec.Cmd) error {
	return func(l *Launcher, _ context.Context, path string, cmd *exec.Cmd) error {
		return l.start(path, append(slices.Clone(before), powerShellArgv(cmd)...)...)
	}
}

// openConsole opens a plain console window. "start" makes one for a program
// that has none; it takes its first argument for the title only if that is
// quoted, which the space sees to.
func openConsole(l *Launcher, _ context.Context, _ string, cmd *exec.Cmd) error {
	return l.start("cmd.exe", append([]string{"/c", "start", "vmup SSH"}, powerShellArgv(cmd)...)...)
}

// powerShellArgv returns a command that runs cmd in PowerShell, which stays
// open to show why it failed. Encoded, the command contains nothing that cmd,
// Windows Terminal or PowerShell itself would take apart.
func powerShellArgv(cmd *exec.Cmd) []string {
	units := utf16.Encode([]rune(powerShellScript(argv(cmd))))
	code := make([]byte, 0, 2*len(units))
	for _, u := range units {
		code = binary.LittleEndian.AppendUint16(code, u)
	}
	return []string{"powershell.exe", "-NoLogo", "-NoExit", "-EncodedCommand", base64.StdEncoding.EncodeToString(code)}
}

func powerShellScript(args []string) string {
	// PowerShell takes typographic quotes for plain ones.
	double := strings.NewReplacer("'", "''", "‘", "‘‘", "’", "’’", "‚", "‚‚", "‛", "‛‛")
	var b strings.Builder
	b.WriteString("&")
	for _, arg := range args {
		b.WriteString(" '" + double.Replace(arg) + "'")
	}
	return b.String()
}
