//go:build server

package main

import (
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/vindhyadatascience/vmup/internal/core"
	"github.com/vindhyadatascience/vmup/internal/desktop"
	"github.com/vindhyadatascience/vmup/internal/fakecloud"
)

// defaultPort is where the user interface is served, on localhost only, unless
// WAILS_SERVER_PORT says otherwise.
const defaultPort = 8791

// fakeEnv is the variable that replaces Google Cloud with a pretend one:
// "1", or "logged-out" to begin without the logins.
const fakeEnv = "VMUP_FAKE_CLOUD"

// run serves the user interface to browsers until it is interrupted.
func run() error {
	var app *application.App
	hooks := desktop.Hooks{
		Emit:    func(name string, data any) { app.Event.Emit(name, data) },
		OpenURL: func(url string) error { return app.Browser.OpenURL(url) },
	}
	var c *core.Core
	switch mode := os.Getenv(fakeEnv); mode {
	case "", "0":
		c = core.New("app")
		log.Print("using the real Google Cloud: what you do here is done to your VMs")
	case "1", "logged-out":
		home, err := os.MkdirTemp("", "vmup-fake-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(home)
		var cloud *fakecloud.Cloud
		if c, cloud, err = fakecloud.New(home, "app"); err != nil {
			return err
		}
		if mode == "logged-out" {
			cloud.SetLogin(core.AuthLogin, false)
			cloud.SetLogin(core.AuthADC, false)
		}
		if err := fakeHooks(&hooks, cloud); err != nil {
			return err
		}
		log.Print("using a pretend Google Cloud with its files in ", home)
	default:
		return fmt.Errorf("%s is %q; use 1 or logged-out", fakeEnv, mode)
	}

	svc := desktop.New(c, version, hooks)
	browsers := &browsers{ids: map[string]*browser{}}
	opts := options(svc)
	opts.Logger = slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	opts.Server.Port = defaultPort
	opts.Assets.Middleware = browsers.middleware
	app = application.New(opts)

	// There is no ApplicationStarted event here.
	svc.Start()
	defer svc.Stop()
	go browsers.watch(svc, hooks.Emit)
	return app.Run()
}

// fakeHooks keeps what App does outside of core from reaching anything real.
func fakeHooks(hooks *desktop.Hooks, cloud *fakecloud.Cloud) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	// Or zsh asks new users to set it up.
	if err := os.WriteFile(filepath.Join(os.Getenv("HOME"), ".zshrc"), nil, 0o600); err != nil {
		return err
	}
	hooks.OpenURL = func(url string) error {
		log.Print("would open in the browser: ", url)
		return nil
	}
	hooks.OpenTerminal = func(id string, cmd *exec.Cmd) error {
		if id == "" {
			id = "the preferred terminal"
		}
		log.Printf("would run in %s: %s", id, strings.Join(cmd.Args, " "))
		return nil
	}
	hooks.SSHCommand = func(vm string) (*exec.Cmd, error) {
		if _, err := core.SSHCommand(vm); err != nil {
			return nil, err
		}
		return fakeSSH(vm), nil
	}
	hooks.LoginCommand = func(kind core.AuthKind) *exec.Cmd {
		cloud.SetLogin(kind, true)
		return exec.Command(self, "-version") // something that succeeds
	}
	return nil
}

// fakeSSH returns a shell that says it is on a VM. It is on this computer.
func fakeSSH(vm string) *exec.Cmd {
	const notice = "Pretending to be connected: this shell runs on your own computer."
	if runtime.GOOS == "windows" {
		return exec.Command("cmd.exe", "/k", "prompt "+vm+"$G$S & echo "+notice)
	}
	cmd := exec.Command("/bin/sh", "-c", `echo "$1"; PS1="you@$2:~\$ " ENV= exec /bin/sh -i`, "sh", notice, vm)
	cmd.Dir = os.Getenv("HOME") // the temporary one
	return cmd
}

// browsers keeps track of the pages that are open. Wails does not say when one
// connects, but every page names itself in its calls, and can be looked up by
// that name for as long as it is connected.
type browsers struct {
	mu  sync.Mutex
	ids map[string]*browser
}

type browser struct {
	seen      time.Time // when it last called or was connected
	connected bool      // it receives events
}

// connectTime is how long a page may take to connect, the first time or again.
const connectTime = time.Minute

func (b *browsers) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if id := r.Header.Get("x-wails-client-id"); id != "" {
			b.mu.Lock()
			if b.ids[id] == nil {
				b.ids[id] = &browser{}
			}
			b.ids[id].seen = time.Now()
			b.mu.Unlock()
		}
		next.ServeHTTP(w, r)
	})
}

// watch tells svc whether any page is open, as if that were the app's window,
// and brings pages up to date when they connect.
func (b *browsers) watch(svc *desktop.App, emit func(string, any)) {
	visible := false
	for range time.Tick(200 * time.Millisecond) {
		open, joined := b.check(func(id string) bool { return application.GetBrowserWindow(id) != nil })
		if open != visible {
			visible = open
			svc.SetVisible(visible)
		}
		if joined {
			// It missed the events since it asked for the state.
			emit(desktop.EventLines, svc.Lines())
			emit(desktop.EventState, svc.State())
		}
	}
}

// check looks every page up. It reports whether any is connected, and whether
// one was not the last time.
func (b *browsers) check(connected func(id string) bool) (open, joined bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for id, page := range b.ids {
		was := page.connected
		page.connected = connected(id)
		switch {
		case page.connected:
			open = true
			page.seen = time.Now()
			joined = joined || !was
		case time.Since(page.seen) > connectTime:
			delete(b.ids, id)
		}
	}
	return open, joined
}
