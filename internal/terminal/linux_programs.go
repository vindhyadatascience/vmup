package terminal

// x-terminal-emulator is what Debian and its relatives call the terminal the
// user or the system has chosen.
var linuxPrograms = []program{
	{Terminal: Terminal{"ghostty", "Ghostty"}, bin: "ghostty", open: with("-e")},
	{Terminal: Terminal{"x-terminal-emulator", "System Terminal"}, bin: "x-terminal-emulator", open: with("-e")},
	{Terminal: Terminal{"gnome-terminal", "GNOME Terminal"}, bin: "gnome-terminal", open: with("--")},
	{Terminal: Terminal{"ptyxis", "Ptyxis"}, bin: "ptyxis", open: with("--new-window", "--")},
	{Terminal: Terminal{"konsole", "Konsole"}, bin: "konsole", open: with("-e")},
	{Terminal: Terminal{"xfce4-terminal", "Xfce Terminal"}, bin: "xfce4-terminal", open: with("-x")},
	{Terminal: Terminal{"kitty", "kitty"}, bin: "kitty", open: with("--single-instance")},
	{Terminal: Terminal{"alacritty", "Alacritty"}, bin: "alacritty", open: with("-e")},
	{Terminal: Terminal{"wezterm", "WezTerm"}, bin: "wezterm", open: with("start", "--")},
	{Terminal: Terminal{"foot", "foot"}, bin: "foot", open: with()},
	{Terminal: Terminal{"xterm", "xterm"}, bin: "xterm", open: with("-e")},
}
