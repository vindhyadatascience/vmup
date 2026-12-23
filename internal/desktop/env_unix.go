//go:build !windows

package desktop

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// importShellEnv takes over from the user's shell what gcloud and terraform
// need. An app started from the Dock or a desktop menu does not get the
// environment the shell's startup files set up, so without this it would not
// find a gcloud that works in the terminal.
func importShellEnv(ctx context.Context) {
	path := filepath.SplitList(os.Getenv("PATH"))
	if os.Getenv("TERM") == "" { // else we were started from a terminal
		env := shellEnv(ctx)
		for name, value := range env {
			if name != "PATH" && wantedEnv(name) && os.Getenv(name) == "" {
				_ = os.Setenv(name, value)
			}
		}
		// The shell's order comes first: it decides which gcloud is used.
		path = append(filepath.SplitList(env["PATH"]), path...)
	}
	for _, dir := range usualDirs() {
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			path = append(path, dir)
		}
	}
	var unique []string
	for _, dir := range path {
		if dir != "" && !slices.Contains(unique, dir) {
			unique = append(unique, dir)
		}
	}
	_ = os.Setenv("PATH", strings.Join(unique, string(filepath.ListSeparator)))
}

// usualDirs is where gcloud usually is, for a shell that does not say.
func usualDirs() []string {
	dirs := []string{
		"/opt/homebrew/bin",
		"/opt/homebrew/share/google-cloud-sdk/bin",
		"/usr/local/bin",
		"/usr/local/share/google-cloud-sdk/bin",
		"/usr/lib/google-cloud-sdk/bin",
		"/snap/bin",
	}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs,
			filepath.Join(home, "google-cloud-sdk", "bin"),
			filepath.Join(home, ".local", "bin"))
	}
	return dirs
}

func wantedEnv(name string) bool {
	switch strings.ToUpper(name) {
	case "GOOGLE_APPLICATION_CREDENTIALS", "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "SSH_AUTH_SOCK":
		return true
	}
	return strings.HasPrefix(name, "CLOUDSDK_")
}

const envMarker = "__VMUP_ENV__"

// shellEnv returns the environment of an interactive login shell, or nil if it
// does not produce one within a few seconds.
func shellEnv(ctx context.Context) map[string]string {
	shell := os.Getenv("SHELL")
	if shell == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	// The startup files may print something too, hence the marker.
	cmd := exec.CommandContext(ctx, shell, "-i", "-l", "-c", "echo "+envMarker+"; /usr/bin/env")
	detach(cmd)
	cmd.Cancel = func() error { killTree(cmd.Process); return nil }
	cmd.WaitDelay = time.Second
	out, _ := cmd.Output() // whatever it did print is worth a look
	return parseEnv(out)
}

func parseEnv(out []byte) map[string]string {
	_, out, ok := bytes.Cut(out, []byte(envMarker+"\n"))
	if !ok {
		return nil
	}
	env := make(map[string]string)
	for line := range strings.Lines(string(out)) {
		if name, value, ok := strings.Cut(strings.TrimSuffix(line, "\n"), "="); ok {
			env[name] = value
		}
	}
	return env
}
