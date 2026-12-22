package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/vindhyadatascience/vmup/internal/desktop"
	"github.com/vindhyadatascience/vmup/internal/pty"
)

// server is a running server build over the pretend cloud.
type server struct {
	t    *testing.T
	host string
	call int
}

// startServer builds the app with the tag "server", whatever tags this test has,
// and starts it.
func startServer(t *testing.T) *server {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "vmup-app")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	if out, err := exec.Command("go", "build", "-tags", "server", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}

	ln, err := net.Listen("tcp", "localhost:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()

	home := t.TempDir()
	var log bytes.Buffer
	cmd := exec.Command(bin)
	cmd.Env = append(os.Environ(), "VMUP_FAKE_CLOUD=1", "WAILS_SERVER_HOST=localhost", "WAILS_SERVER_PORT="+strconv.Itoa(port),
		"HOME="+home, "USERPROFILE="+home, "TMPDIR="+t.TempDir(),
		"TERM=dumb") // or it asks the login shell for its environment
	cmd.Stdout, cmd.Stderr = &log, &log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-exited
		if t.Failed() {
			t.Logf("the server's log:\n%s", log.String())
		}
		if _, err := os.Stat(filepath.Join(home, ".vmup")); !os.IsNotExist(err) {
			t.Errorf("it used the user's own data directory: %v", err)
		}
	})

	s := &server{t: t, host: "localhost:" + strconv.Itoa(port)}
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		resp, err := http.Get("http://" + s.host + "/health")
		if err == nil {
			resp.Body.Close()
			return s
		}
		select {
		case <-exited:
			t.Fatal("the server ended")
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("the server does not answer:", err)
		}
	}
}

const clientID = "smoke-test"

// invoke calls a method of desktop.App as the page does and decodes its result
// into result, unless that is nil.
func (s *server) invoke(method string, result any, args ...any) {
	s.t.Helper()
	s.call++
	if args == nil {
		args = []any{}
	}
	body, err := json.Marshal(map[string]any{"object": 0, "method": 0, "args": map[string]any{
		"call-id":    fmt.Sprint("call-", s.call),
		"methodName": "github.com/vindhyadatascience/vmup/internal/desktop.App." + method,
		"args":       args,
	}})
	if err != nil {
		s.t.Fatal(err)
	}
	req, err := http.NewRequest("POST", "http://"+s.host+"/wails/runtime", bytes.NewReader(body))
	if err != nil {
		s.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-wails-client-id", clientID)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK {
		s.t.Fatalf("%s: %s: %s %v", method, resp.Status, data, err)
	}
	if result != nil {
		if err := json.Unmarshal(data, result); err != nil {
			s.t.Fatalf("%s: %v in %s", method, err, data)
		}
	}
}

func vmState(st desktop.State, name string) desktop.VMState {
	i := slices.IndexFunc(st.VMs, func(vm desktop.VM) bool { return vm.Name == name })
	if i < 0 {
		return ""
	}
	return st.VMs[i].State
}

func TestServerBuild(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and runs the app")
	}
	s := startServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// The page asks for the state first and connects for events after that.
	var st desktop.State
	s.invoke("State", &st)
	ws, _, err := websocket.Dial(ctx, "ws://"+s.host+"/wails/events?clientId="+clientID, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	ws.SetReadLimit(1 << 20)
	wait := func(what string, ok func(desktop.State) bool) {
		t.Helper()
		for {
			var event struct {
				Name string          `json:"name"`
				Data json.RawMessage `json:"data"`
			}
			if err := wsjson.Read(ctx, ws, &event); err != nil {
				t.Fatalf("waiting for %s: %v; the last state is %+v", what, err, st)
			}
			if event.Name != desktop.EventState {
				continue
			}
			st = desktop.State{}
			if err := json.Unmarshal(event.Data, &st); err != nil {
				t.Fatal(err)
			}
			if ok(st) {
				return
			}
		}
	}

	// Even if the VMs were loaded before it connected.
	wait("the VMs", func(st desktop.State) bool { return st.Loaded && st.Preflight != nil && st.Preflight.Ready })
	if len(st.VMs) != 3 || vmState(st, "analysis") != desktop.VMRunning || vmState(st, "training") != desktop.VMStopped {
		t.Fatalf("VMs %+v", st.VMs)
	}
	if len(st.Disks) != 2 {
		t.Errorf("disks %+v", st.Disks)
	}

	if runtime.GOOS != "windows" {
		// What a terminal shows comes with attaching to it and as events.
		var id int
		s.invoke("OpenVMTerminal", &id, "analysis")
		var replay pty.Replay
		s.invoke("AttachTerminal", &replay, id)
		s.invoke("TypeInTerminal", nil, id, "echo $((6*7))x\r")
		shown := replay.Data
		for !bytes.Contains(shown, []byte("42x")) {
			var event struct {
				Name string          `json:"name"`
				Data json.RawMessage `json:"data"`
			}
			if err := wsjson.Read(ctx, ws, &event); err != nil {
				t.Fatalf("waiting for the terminal: %v; it shows %q", err, shown)
			}
			if event.Name == desktop.EventTerm {
				var out pty.Output
				if err := json.Unmarshal(event.Data, &out); err != nil {
					t.Fatal(err)
				}
				shown = append(shown, out.Data...)
			}
		}
	}

	s.invoke("StopVM", nil, "analysis")
	wait("the question", func(st desktop.State) bool { return st.Question != nil })
	if got := vmState(st, "analysis"); got != desktop.VMRunning {
		t.Errorf("analysis is %s before the answer", got)
	}
	s.invoke("Answer", nil, st.Question.ID, true)
	wait("analysis to stop", func(st desktop.State) bool { return vmState(st, "analysis") == desktop.VMStopped })
}
