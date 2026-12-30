//go:build !linux || desktop

package main

import (
	"fmt"
	"math"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/window"

	"github.com/vindhyadatascience/vmup/internal/config"
	"github.com/vindhyadatascience/vmup/internal/desktop"
	"github.com/vindhyadatascience/vmup/internal/pty"
)

// fakeScreen is the whole app on the pretend cloud, laid out but not drawn.
func fakeScreen(t *testing.T, mode string) *screen {
	t.Helper()
	t.Setenv(fakeEnv, mode)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := config.SaveSettings(config.Settings{}); err != nil { // forget those of an earlier test
		t.Fatal(err)
	}
	s := newScreen()
	hooks := desktop.Hooks{
		Emit: func(_ string, data any) {
			switch data := data.(type) {
			case pty.Output:
				s.output(data)
			case []desktop.Line:
				s.addLines(data)
			}
		},
		StateChanged: s.setState,
		Show:         func() {},
		OpenURL:      func(string) error { return nil },
		Quit:         func() {},
	}
	c, done, err := newCore(&hooks)
	if err != nil {
		t.Fatal(err)
	}
	s.svc = desktop.New(c, "test", hooks)
	t.Cleanup(func() { s.svc.Stop(); done() })
	ui := fluidui.NewUI()
	if err := ui.AddTree(s.content()); err != nil {
		t.Fatal(err)
	}
	if err := ui.Layout(fluidui.Rect{W: s.width, H: s.height}); err != nil {
		t.Fatal(err)
	}
	s.attach(&window.View{UI: ui}, "light")
	s.svc.SetVisible(true)
	s.svc.Start()
	return s
}

// until runs what was posted until yes is true.
func (s *screen) until(t *testing.T, what string, yes func() bool) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		s.ui.Flush()
		s.update()
		if yes() {
			_ = s.ui.Layout(s.ui.Viewport)
			return
		}
		if time.Now().After(end) {
			t.Fatalf("no %s", what)
		}
	}
}

// audit fails for what a screen reader could not use in the window as it is.
func audit(t *testing.T, s *screen, what string) map[string]fluidui.AccessibilityNode {
	t.Helper()
	if err := s.ui.Layout(s.ui.Viewport); err != nil {
		t.Fatal(err)
	}
	nodes, roles := map[string]fluidui.AccessibilityNode{}, map[fluidui.AccessibilityID]fluidui.AccessibilityRole{}
	names := map[string]string{}
	in := map[fluidui.AccessibilityID]string{} // the names of what a widget is in
	for _, n := range s.ui.AccessibilityTree() {
		roles[n.ID] = n.Role
		if in[n.ID] = in[n.Parent]; n.Name != "" {
			in[n.ID] = n.Name
		}
		if n.WidgetID != "" {
			nodes[n.WidgetID] = n
		}
		if n.Name != strings.TrimSpace(n.Name) {
			t.Errorf("%s: %s is called %q, with a space about it", what, n.WidgetID, n.Name)
		}
		used := n.Actions&(fluidui.AccessibilityActivate|fluidui.AccessibilityFocus) != 0
		switch n.Role {
		case fluidui.AccessibilityGroup, fluidui.AccessibilitySeparator, fluidui.AccessibilityText:
			continue
		case fluidui.AccessibilityListItem:
			if roles[n.Parent] != fluidui.AccessibilityList {
				t.Errorf("%s: %s is a row of %q, not of a list", what, n.WidgetID, roles[n.Parent])
			}
			if n.Selected == "" {
				t.Errorf("%s: %s does not say whether it is chosen", what, n.WidgetID)
			}
		}
		if n.Name == "" && n.WidgetID != "palette::a11y:results" { // that is the toolkit's
			t.Errorf("%s: %s, a %s, has no name", what, n.WidgetID, n.Role)
		}
		if !used || n.Name == "Close" || strings.HasPrefix(n.WidgetID, "toasts::") {
			continue
		}
		key := string(n.Role) + " " + n.Name + " in " + in[n.Parent]
		if other, ok := names[key]; ok {
			t.Errorf("%s: %s and %s are both a %s", what, other, n.WidgetID, key)
		}
		names[key] = n.WidgetID
	}
	return nodes
}

func TestEveryControlHasName(t *testing.T) {
	s := fakeScreen(t, "many")
	s.until(t, "VMs", func() bool {
		return s.state.Loaded && len(s.state.VMs) > 5 && s.state.Preflight != nil && len(s.state.Disks) > 0
	})
	s.until(t, "details", func() bool { return s.infos["analysis"].Password != "" })

	s.go_(place{pageMachine, "analysis", tabOverview})
	nodes := audit(t, s, "overview")
	if n := nodes["vm-analysis"]; n.Selected != fluidui.AccessibilityTrue {
		t.Error("the VM shown is not chosen in the sidebar")
	}
	if n := nodes["tab-overview"]; n.Selected != fluidui.AccessibilityTrue || nodes["tab-files"].Selected != fluidui.AccessibilityFalse {
		t.Error("the tab shown is not chosen")
	}
	if n := nodes["password-value"]; n.Name != "Hidden" {
		t.Errorf("the hidden password reads %q", n.Name)
	}
	if n := nodes["facts"]; n.Name != "Machine" {
		t.Errorf("the card with the title Machine is called %q", n.Name)
	}
	s.go_(place{pageMachine, "analysis", tabFiles})
	if n := audit(t, s, "files")["files-remote"]; n.Description != "~ is your home folder on the VM." {
		t.Errorf("the path on the VM is explained by %q", n.Description)
	}
	for _, page := range []string{pageDisks, pageSettings, pageActivity} {
		s.go_(place{page: page})
		audit(t, s, page)
	}

	s.openForm("")
	s.until(t, "form", func() bool { return s.form.ready && s.form.waiting() == "" })
	s.addPort(s.form, "", "", "")
	audit(t, s, "form")
	s.form.name.Set("")
	s.reviewForm()
	s.ui.Flush()
	if n := audit(t, s, "form that is wrong")["form-name"]; !n.Invalid || !n.Focused || !strings.HasPrefix(n.Description, "Give the VM a name.") {
		t.Errorf("the missing name: invalid %v, focused %v, %q", n.Invalid, n.Focused, n.Description)
	}
	for what, open := range map[string]func(){
		"palette": s.openPalette, "new disk": func() { s.newDisk(false) }, "import": func() { s.newDisk(true) },
		"attach": func() { s.attachDisk("analysis", "") }, "detach": func() { s.detachDisk("datasets", []string{"analysis"}) },
		"shortcuts": s.showShortcuts,
	} {
		s.closeDialog()
		open()
		s.ui.Flush()
		audit(t, s, what)
	}
	s.closeDialog()

	s.openTerminal("analysis")
	s.until(t, "terminal", func() bool { return s.at.term() != 0 })
	id := s.at.term()
	s.openFind()
	if n := audit(t, s, "terminal")[fmt.Sprint("term-", id)]; n.Name != "Terminal on analysis" || n.Role != fluidui.AccessibilityTextArea {
		t.Errorf("the terminal is a %s called %q", n.Role, n.Name)
	}
	s.start("", func() (int, error) { return s.svc.StopVM("analysis") })
	s.until(t, "question", func() bool { return s.state.Question != nil })
	audit(t, s, "question")
}

func TestSetupHasNames(t *testing.T) {
	s := fakeScreen(t, "setup")
	s.until(t, "setup", func() bool { return s.state.Preflight != nil && s.needsSetup() })
	if n := audit(t, s, "setup")["step-1-mark"]; n.Name != "Done" {
		t.Errorf("the step that is done is marked %q", n.Name)
	}
}

// The order of Tab is that of reading, and a terminal does not keep the keyboard.
func TestTabOrder(t *testing.T) {
	s, v, sent := termScreen(t, "")
	s.ui.FocusWidget("search")
	var order []string
	for range 40 {
		at := s.ui.Focused()
		if slices.Contains(order, at) {
			break
		}
		if order = append(order, at); at == v.term.Root().ID {
			break
		}
		s.ui.KeyDown(fluidui.KeyTab, false)
	}
	last := -1
	for _, id := range []string{"search", "refresh", "vm-a", "vm-b", "vm:local", "nav-settings", "vm-stop", "vm-menu", "tab-overview", "tab-1", "close-1", "open-terminal", "find-open", "term-1"} {
		i := slices.Index(order, id)
		if i <= last {
			t.Errorf("%s comes at %d, after %d, in %v", id, i, last, order)
		}
		last = i
	}
	sent()
	s.ui.KeyDown(fluidui.KeyTab, false)
	if got := sent(); got != "\t" || s.ui.Focused() != "term-1" {
		t.Errorf("Tab in the terminal sent %q and left the keyboard at %s", got, s.ui.Focused())
	}
	leave := fluidui.Modifiers{Meta: true, Shift: true}
	if runtime.GOOS != "darwin" {
		leave = fluidui.Modifiers{Control: true, Shift: true, Alt: true}
	}
	_ = s.ui.KeyDownWithModifiers("[", leave)
	if s.at.term() != 0 || s.ui.Focused() == "term-1" {
		t.Errorf("the key for the tab before left the keyboard at %s", s.ui.Focused())
	}
}

func TestToastsAreSpoken(t *testing.T) {
	s, _ := pressScreen(t)
	last := func() (said fluidui.AccessibilityAnnouncement) {
		if all := s.ui.AccessibilityAnnouncements(0); len(all) > 0 {
			said = all[len(all)-1]
		}
		return said
	}
	s.toast("Could not stop a", "It is gone.", fluidui.Destructive)
	if got := last(); got.Text != "Could not stop a. It is gone" || !got.Assertive {
		t.Errorf("a failure is said as %+v", got)
	}
	s.toast("Copied", "", fluidui.Default)
	if got := last(); got.Text != "Copied" || got.Assertive {
		t.Errorf("a success is said as %+v", got)
	}
	st := s.state
	st.Seq++
	st.Ops = []desktop.Op{{ID: 1, VM: "a", Title: "Update a", Status: desktop.OpRunning}}
	s.setState(st)
	s.ui.Flush()
	st.Seq++
	st.Ops = []desktop.Op{{ID: 1, VM: "a", Title: "Update a", Status: desktop.OpDone, Ended: 1}}
	s.setState(st) // the page of a is shown, so there is no toast
	s.ui.Flush()
	if got := last(); got.Text != "Updated a" || len(s.toasts.State()) != 2 {
		t.Errorf("what the page shows is said as %+v, with %d toasts", got, len(s.toasts.State()))
	}
}

func TestTerminalIsRead(t *testing.T) {
	s, v, sent := termScreen(t, "one\r\n\r\n漢字 $ ab")
	if !v.read() {
		t.Fatal("it was not read")
	}
	if s.ui.Focused(); sent() != "" {
		t.Error("the program heard of it")
	}
	snap := v.AccessibilityText()
	if snap.Value != "one\n\n漢字 $ ab" || snap.Caret != len([]rune(snap.Value)) || !snap.ReadOnly {
		t.Errorf("read %q with the caret at %d", snap.Value, snap.Caret)
	}
	if err := snap.Validate(); err != nil {
		t.Error(err)
	}
	v.write([]byte("\x1b[3D"))
	v.read()
	if got := v.AccessibilityText().Caret; got != 9 {
		t.Errorf("the caret is at %d, want 9", got)
	}
	v.write([]byte("\r\n" + strings.Repeat("x\r\n", 100) + "end"))
	v.read()
	if got := v.AccessibilityText(); strings.Contains(got.Value, "one") || !strings.HasSuffix(got.Value, "x\nend") || got.Caret != len(got.Value) {
		t.Errorf("after more output: %q, %d", got.Value, got.Caret)
	}
	v.selectText(v.text(), 0, 3)
	v.write([]byte("!"))
	if v.read() || v.selected() != "one" {
		t.Errorf("reading left %q selected", v.selected())
	}
	v.unselect()
	v.write([]byte("\x1b[31")) // the rest is still to come
	if v.read() {
		t.Error("read in the middle of a sequence")
	}
}

func TestComposeInTerminal(t *testing.T) {
	s, v, sent := termScreen(t, "$ ")
	s.focusTerminal(1)
	begin := func() *fluidui.TextInputSession {
		t.Helper()
		in := s.ui.BeginTextInput()
		if in == nil {
			t.Fatal("no session")
		}
		return in
	}
	in := begin()
	at, ok := in.Context()
	if x, y := over(v, 0, 2); !ok || math.Abs(at.CaretBounds.X+cellWidth/2-x) > 1 || math.Abs(at.CaretBounds.Y+lineHeight/2-y) > 1 {
		t.Errorf("the candidates are at %v, want %v, %v", at.CaretBounds, x, y)
	}
	in.Update(fluidui.TextComposition{Text: "かん", SelectionStart: 2, SelectionEnd: 2})
	if v.composing == nil || v.composing.value.Text != "かん" || sent() != "" {
		t.Error("what is being composed is not shown, or was sent")
	}
	v.write([]byte("output"))
	if !in.Valid() {
		t.Error("output ended it")
	}
	in.Commit(fluidui.TextInputCommit{Text: "漢"})
	if got := sent(); got != "漢" || v.composing != nil {
		t.Errorf("sent %q", got)
	}
	in = begin()
	in.Update(fluidui.TextComposition{Text: "x"})
	in.Cancel()
	if got := sent(); got != "" || v.composing != nil {
		t.Errorf("cancelled, but sent %q", got)
	}

	// Alt with a key is an escape before its text, and only before that one. On a Mac
	// it is how characters are typed.
	alt := "\x1b"
	if runtime.GOOS == "darwin" {
		alt = ""
	}
	_ = s.ui.KeyDownWithModifiers("b", fluidui.Modifiers{Alt: true})
	begin().Commit(fluidui.TextInputCommit{Text: "b"})
	begin().Commit(fluidui.TextInputCommit{Text: "c"})
	if got := sent(); got != alt+"bc" {
		t.Errorf("Alt+B and C sent %q", got)
	}
	_ = s.ui.KeyDownWithModifiers("e", fluidui.Modifiers{Alt: true}) // a dead key
	in = begin()
	in.Update(fluidui.TextComposition{Text: "´", SelectionStart: 1, SelectionEnd: 1})
	in.Commit(fluidui.TextInputCommit{Text: "é"})
	if got := sent(); got != "é" {
		t.Errorf("a dead key and E sent %q", got)
	}
}
