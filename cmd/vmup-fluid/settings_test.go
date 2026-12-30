//go:build !linux || desktop

package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/window"

	"github.com/vindhyadatascience/vmup/internal/config"
	"github.com/vindhyadatascience/vmup/internal/core"
	"github.com/vindhyadatascience/vmup/internal/desktop"
	"github.com/vindhyadatascience/vmup/internal/fakecloud"
)

// cloudScreen is a laid out screen on a pretend cloud that arrange has changed.
func cloudScreen(t *testing.T, arrange func(*fakecloud.Cloud)) *screen {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home) // to have them restored
	t.Setenv("USERPROFILE", home)
	if err := config.SaveSettings(config.Settings{}); err != nil { // forget those of an earlier test
		t.Fatal(err)
	}
	c, cloud, err := fakecloud.New(home, "app")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = config.SaveSettings(config.Settings{}) })
	cloud.Delay = 10 * time.Millisecond
	arrange(cloud)
	s, _ := pressScreen(t)
	s.state = desktop.State{}
	hooks := desktop.Hooks{StateChanged: s.setState, Emit: func(_ string, data any) {
		if lines, ok := data.([]desktop.Line); ok {
			s.addLines(lines)
		}
	}}
	if err := fakecloud.Hooks(&hooks, cloud); err != nil {
		t.Fatal(err)
	}
	s.svc = desktop.New(c, "test", hooks)
	s.theming = newTheming(&window.View{UI: s.ui}, core.ThemeSystem)
	s.svc.SetVisible(true)
	s.svc.Start()
	t.Cleanup(s.svc.Stop)
	until(t, s, "the VMs", func() bool { return s.state.Loaded && s.state.Preflight != nil })
	return s
}

func loggedOut(c *fakecloud.Cloud) {
	c.SetLogin(core.AuthLogin, false)
	c.SetLogin(core.AuthADC, false)
}

func TestSetupLogins(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the pretend login always works at once there")
	}
	s := cloudScreen(t, func(c *fakecloud.Cloud) {
		loggedOut(c)
		c.LoginTime, c.FailLogins = 300*time.Millisecond, 1
	})
	var copied string
	s.setClipboard = func(t string) bool { copied = t; return true }
	if !s.has("setup") || !s.has("step-1-mark") || s.has("sidebar") {
		t.Fatal("no setup")
	}
	press(t, s, "login")
	until(t, s, "the link", func() bool { return s.has("login-link") && s.has("login-cancel") })
	if press(t, s, "login-link"); !strings.HasPrefix(copied, "https://accounts.") {
		t.Errorf("copied %q", copied)
	}
	until(t, s, "why it failed", func() bool { return s.has("step-2-problem") })
	if got := says(s, "step-2-problem"); got != "The login did not finish. There was a problem with web authentication." {
		t.Errorf("it says %q", got)
	}
	if !s.has("setup-log") || !s.has("login") {
		t.Error("no log or no other try")
	}
	if n := len(s.toasts.State()); n != 0 {
		t.Errorf("%d toasts as well", n)
	}
	press(t, s, "login")
	until(t, s, "the VMs, with the other login to do", func() bool { return !s.has("setup") && s.has("notice-text") })
	press(t, s, "login")
	until(t, s, "all is set up", func() bool { return s.state.Preflight.Ready && !s.has("notice-text") })
}

// A login that runs out must not take the terminals and the rest away.
func TestLoginThatRunsOut(t *testing.T) {
	s, _ := pressScreen(t)
	s.setState(desktop.State{Seq: 10, Loaded: true, VMs: s.state.VMs, Preflight: &desktop.Preflight{GCloudInstalled: true, LoggedIn: true, ADC: true, Ready: true}})
	s.ui.Flush()
	s.setState(desktop.State{Seq: 11, Loaded: true, VMs: s.state.VMs, Preflight: &desktop.Preflight{GCloudInstalled: true}})
	s.ui.Flush()
	if s.needsSetup() || !s.has("notice-text") {
		t.Errorf("setup %v, banner %v", s.needsSetup(), s.has("notice-text"))
	}
}

func TestSetupWithoutGCloud(t *testing.T) {
	s := cloudScreen(t, func(c *fakecloud.Cloud) { c.NoGCloud = true })
	if !s.has("setup-install") || s.has("login") || s.has("step-1-problem") {
		t.Error("the first step is not the one to do")
	}
	press(t, s, "setup-check")
	until(t, s, "that it is still missing", func() bool { return strings.Contains(says(s, "step-1-problem"), "still not found") })
	s.shortcut(",", map[bool]fluidui.Modifiers{true: {Meta: true}, false: {Control: true, Shift: true}}[runtime.GOOS == "darwin"])
	s.ui.Flush()
	if !s.has("set-dir") || s.has("setup") || !s.has("notice-install") {
		t.Error("the settings cannot be reached")
	}
}

func TestSettingsPage(t *testing.T) {
	s := cloudScreen(t, func(*fakecloud.Cloud) {})
	s.go_(place{page: pageSettings})
	s.ui.Flush()
	disabled := func(id string) bool { w, ok := s.ui.Lookup(id); return !ok || w.Disabled }

	pick := func(id string, key fluidui.Key) {
		s.ui.FocusWidget(id)
		s.ui.KeyDown(fluidui.KeyEnter, false)
		s.ui.KeyDown(key, false)
		s.ui.KeyDown(fluidui.KeyEnter, false)
		s.ui.Flush()
	}
	pick("set-theme", fluidui.KeyEnd)
	until(t, s, "the dark theme", func() bool { return s.state.Settings.Theme == core.ThemeDark && s.palette().dark })
	if s.attach(&window.View{UI: s.ui}, ""); s.theming.mode != core.ThemeDark {
		t.Errorf("the next window begins with the theme %q", s.theming.mode)
	}

	if !disabled("set-images-save") {
		t.Error("Save with nothing to save")
	}
	enter(t, s, "set-images", " mine ")
	if disabled("set-images-save") {
		t.Error("Save is disabled")
	}
	s.ui.KeyDown(fluidui.KeyEnter, false)
	until(t, s, "the image project", func() bool { return s.state.Settings.ImageProject == "mine" && value(s, "set-images") == "mine" })
	until(t, s, "nothing to save", func() bool { return disabled("set-images-save") })

	old := s.state.Settings.DataDir
	enter(t, s, "set-dir", filepath.Join(old, "inside"))
	press(t, s, "set-dir-save")
	until(t, s, "why not there", func() bool { return strings.Contains(says(s, "set-dir-problem"), "inside") })
	if w, _ := s.ui.Lookup("set-dir"); !w.Invalid || s.ui.Focused() != "set-dir" {
		t.Error("the field is not pointed out")
	}
	dir := filepath.Join(filepath.Dir(old), "elsewhere")
	enter(t, s, "set-dir", dir)
	if says(s, "set-dir-problem") != "" {
		t.Error("the problem outlasts the change")
	}

	// A VM of the same name in the way.
	taken := filepath.Join(dir, "projects", "training")
	if err := os.MkdirAll(taken, 0o755); err != nil {
		t.Fatal(err)
	}
	press(t, s, "set-dir-save")
	until(t, s, "the plan", func() bool { return s.has("dir-ok") })
	if got := says(s, "dir-how-hint"); !strings.Contains(got, "taken: VM training.") || !strings.Contains(got, "costing money") {
		t.Errorf("it says %q", got)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	press(t, s, "dialog-cancel")
	press(t, s, "set-dir-save")
	until(t, s, "the plan", func() bool { return strings.Contains(says(s, "dir-how-hint"), "keeps managing") })
	if got := says(s, "dir-from-vms"); got != "3 VMs: analysis, fail-to-start, training" {
		t.Errorf("from: %q", got)
	}
	if got := says(s, "dir-to-path"); got != filepath.Join("~", "elsewhere") {
		t.Errorf("to: %q", got)
	}
	press(t, s, "dir-ok")
	until(t, s, "the move", func() bool {
		return s.state.Settings.DataDir == dir && s.login() == nil && s.running(func(desktop.Op) bool { return true }) == nil
	})
	if len(s.state.VMs) != 3 || s.at.page != pageActivity {
		t.Errorf("%d VMs, at %v", len(s.state.VMs), s.at)
	}
	s.go_(place{page: pageSettings})
	s.ui.Flush()
	if got := value(s, "set-dir"); got != dir {
		t.Errorf("the field has %s", got)
	}
}

func TestSettingsFollow(t *testing.T) {
	f := newSettingsForm(desktop.Settings{ImageProject: "a", DataDir: "/a"}, core.ThemeSystem)
	f.dir.Set("/typed")
	f.follow(desktop.Settings{ImageProject: "b", DataDir: "/b", Terminal: "kitty"})
	if got := f.images.Get() + " " + f.dir.Get() + " " + f.terminal.Get(); got != "b /typed kitty" {
		t.Errorf("fields %s", got)
	}
}

func TestLoginProblem(t *testing.T) {
	for text, want := range map[string]string{
		"ERROR: (gcloud.auth.login) No browser.": "No browser.",
		"ERROR: Something (else) broke":          "Something (else) broke",
		"Continue":                               "",
	} {
		if got := loginProblem([]desktop.Line{{Text: "Opening"}, {Text: text}, {Text: "  "}}); got != want {
			t.Errorf("%q: %q", text, got)
		}
	}
	if got := loginLink([]desktop.Line{{Text: "Visit:"}, {Text: "see https://a.example"}, {Text: "    https://b.example/x?y"}}); got != "https://b.example/x?y" {
		t.Errorf("link %q", got)
	}
}

func TestSomeNames(t *testing.T) {
	var items []desktop.DataItem
	for _, n := range strings.Fields("a b c d e f g h") {
		items = append(items, desktop.DataItem{Name: n})
	}
	if got := someNames(items); got != "a, b, c, d, e, f, 2 more" {
		t.Error(got)
	}
	if got := someNames(items[:2]); got != "a, b" {
		t.Error(got)
	}
}
