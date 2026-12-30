//go:build !linux || desktop

package main

import (
	"cmp"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"

	"github.com/vindhyadatascience/vmup/internal/core"
	"github.com/vindhyadatascience/vmup/internal/desktop"
	"github.com/vindhyadatascience/vmup/internal/terminal"
)

// automatic stands for the empty ID of the automatic terminal: a choice of the
// toolkit has to have a value.
const automatic = "automatic"

// settingsForm is what the user has typed on the Settings page.
type settingsForm struct {
	saved                     desktop.Settings // what the fields began with
	images, dir               *fluidui.Property[string]
	terminal, theme           *fluidui.Property[string]
	imagesProblem, dirProblem *fluidui.Property[string]
}

func newSettingsForm(set desktop.Settings, theme string) *settingsForm {
	return &settingsForm{saved: set, images: fluidui.NewProperty(set.ImageProject), dir: fluidui.NewProperty(set.DataDir),
		terminal: fluidui.NewProperty(cmp.Or(set.Terminal, automatic)), theme: fluidui.NewProperty(theme),
		imagesProblem: fluidui.NewProperty(""), dirProblem: fluidui.NewProperty("")}
}

// follow takes over settings that were changed, here or by another vmup program,
// but not where the user has typed something else since.
func (f *settingsForm) follow(set desktop.Settings) {
	for _, v := range []struct {
		field   *fluidui.Property[string]
		was, is string
	}{{f.images, f.saved.ImageProject, set.ImageProject}, {f.dir, f.saved.DataDir, set.DataDir}} {
		if typed := v.field.Get(); v.was != v.is && (typed == v.was || strings.TrimSpace(typed) == v.is) {
			v.field.Set(v.is)
		}
	}
	if f.saved.Terminal != set.Terminal {
		f.terminal.Set(cmp.Or(set.Terminal, automatic))
	}
	f.saved = set
}

func (s *screen) renderSettings() {
	set := s.state.Settings
	if s.setting == nil {
		s.setting = newSettingsForm(set, s.theming.mode)
	}
	s.setting.follow(set)
	s.region("page", []any{"settings", set, s.palette().dark, s.compact(), s.wide()}, func() el { return s.settingsPage(set, s.setting) })
}

// saySetting puts what is wrong with a setting at its field, or takes it away.
func (s *screen) saySetting(id string, at *fluidui.Property[string], problem string) {
	at.Set(problem)
	if w, ok := s.ui.Lookup(id); ok {
		w.Invalid = problem != ""
	}
}

// refuseSetting shows why a setting was not taken, and lets the user correct it.
func (s *screen) refuseSetting(id string, at *fluidui.Property[string], err error) {
	why := err.Error()
	var invalid *core.InvalidConfigError
	if errors.As(err, &invalid) {
		why = invalid.Reason
	}
	s.saySetting(id, at, sentence(why)+".")
	s.ui.FocusWidget(id)
}

func (s *screen) settingsPage(set desktop.Settings, f *settingsForm) el {
	card := func(id, title string, children ...el) el { return formCard(id, title, space3, children...) }
	changed := func(p *fluidui.Property[string], saved string) bool { return strings.TrimSpace(p.Get()) != saved }
	enabled := func(p *fluidui.Property[string], saved string) fluidui.Ref[bool] {
		return fluidui.Computed(p, func(t string) bool { return strings.TrimSpace(t) != saved })
	}
	// typed is a field whose value is saved with the last of its buttons, or Enter.
	typed := func(id, label, hint, placeholder, saved string, p, problem *fluidui.Property[string], save func(), buttons ...el) el {
		control := fluidui.Input().Placeholder(placeholder).BindValue(p).
			OnChange(func(string) { s.saySetting(id, problem, "") }).
			OnCommit(func(string) {
				if changed(p, saved) {
					save()
				}
			})
		row := []el{s.noteField(problem, id, label, hint, control).Grow(1).Basis(px(0)).MinWidth(px(0))}
		for _, b := range buttons {
			row = append(row, b.Margin(28, 0, 0, 0)) // beside the field, below its label
		}
		return fluidui.FlexRow(row...).ID(id + "-row").Gap(space2).Align(fluidui.AlignStart).Fluid()
	}

	theme := field("set-theme", "Theme", "", fluidui.Select().Options([]fluidui.SelectOption{
		{Value: core.ThemeSystem, Label: "Same as the computer"}, {Value: core.ThemeLight, Label: "Light"}, {Value: core.ThemeDark, Label: "Dark"},
	}).BindValue(f.theme).OnChange(func(mode string) {
		s.post(func() { s.theming.mode = mode; s.theming.apply(); s.render() })
		s.do("Could not save the theme", func() error { return s.svc.SetTheme(mode) })
	}))
	terminals := []fluidui.SelectOption{{Value: automatic, Label: automaticTerminal(set)}}
	for _, t := range set.Terminals {
		terminals = append(terminals, fluidui.SelectOption{Value: t.ID, Label: t.Name})
	}
	if set.Terminal != "" && !slices.ContainsFunc(set.Terminals, func(t terminal.Terminal) bool { return t.ID == set.Terminal }) {
		terminals = append(terminals, fluidui.SelectOption{Value: set.Terminal, Label: set.Terminal + " (not installed)"})
	}
	outside := field("set-terminal", "Other terminal", "The one that “Open in another terminal” uses.",
		fluidui.Select().Options(terminals).BindValue(f.terminal).OnChange(func(id string) {
			if id == automatic {
				id = ""
			}
			s.do("Could not save the terminal", func() error {
				err := s.svc.SetTerminal(id)
				if err != nil {
					s.post(func() { f.terminal.Set(cmp.Or(s.state.Settings.Terminal, automatic)) })
				}
				return err
			})
		}))

	saveImages := func() {
		project := f.images.Get()
		go func() {
			if err := s.svc.SetImageProject(project); err != nil {
				s.post(func() { s.refuseSetting("set-images", f.imagesProblem, err) })
			}
		}()
	}
	images := typed("set-images", "Image project", "A Google Cloud project whose images are offered first for a new VM. Leave it empty for the public ones only.",
		"None", set.ImageProject, f.images, f.imagesProblem, saveImages,
		button("set-images-save", "Save", 0, fluidui.Outline, saveImages).AccessibleName("Save the image project").BindEnabled(enabled(f.images, set.ImageProject)))

	changeDir := func() { s.planDataDir(f) }
	dir := typed("set-dir", "Data folder", "The configuration and Terraform state of your VMs and disks. The vmup command line uses it too. Leave it empty for the usual one.",
		set.DefaultDataDir, set.DataDir, f.dir, f.dirProblem, changeDir,
		button("set-dir-pick", "Folder…", 0, fluidui.Outline, func() {
			from := f.dir.Get()
			go func() {
				p, err := s.pickPath(true, from)
				if err != nil {
					log.Print("choosing a folder: ", err)
				}
				if p != "" {
					s.post(func() { f.dir.Set(p); s.saySetting("set-dir", f.dirProblem, "") })
				}
			}()
		}),
		button("set-dir-save", "Change…", 0, fluidui.Outline, changeDir).AccessibleName("Change the data folder").BindEnabled(enabled(f.dir, set.DataDir)))

	return scrollRegion("page", s.formColumns(), append(s.twoColumns("set-columns",
		[]el{card("set-look", "Appearance", theme), card("set-terminals", "Terminals", outside)},
		[]el{card("set-vms", "New VMs", images), card("set-data", "Data", dir)},
	), small("set-version", "vmup "+version))...)
}

func automaticTerminal(set desktop.Settings) string {
	if set.AutomaticTerminal == "" {
		return "Automatic"
	}
	return "Automatic (" + set.AutomaticTerminal + ")"
}

// planDataDir finds out what another data folder would mean, and asks.
func (s *screen) planDataDir(f *settingsForm) {
	s.saySetting("set-dir", f.dirProblem, "")
	dir := f.dir.Get()
	go func() {
		plan, err := s.svc.PlanDataDir(dir)
		s.post(func() {
			switch {
			case s.setting != f || s.at.page != pageSettings: // the user has gone on
			case err != nil:
				s.refuseSetting("set-dir", f.dirProblem, err)
			default:
				s.changeDataDir(plan)
			}
		})
	}()
}

// someNames lists the names of what a data folder holds, but not dozens of them.
func someNames(items []desktop.DataItem) string {
	const most = 6
	var names []string
	for _, i := range items[:min(len(items), most)] {
		names = append(names, i.Name)
	}
	if more := len(items) - most; more > 0 {
		names = append(names, fmt.Sprint(more, " more"))
	}
	return strings.Join(names, ", ")
}

// fromHome shortens a path in the user's home folder.
func fromHome(path string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	if rest, ok := strings.CutPrefix(path, home+string(filepath.Separator)); ok {
		return "~" + string(filepath.Separator) + rest
	}
	return path
}

// inTheWay words why the data cannot be moved: core lists the names that are taken,
// one to a line.
func inTheWay(cannot string) string {
	first, names, ok := strings.Cut(cannot, "\n")
	if !ok {
		return "They cannot be moved there: " + first + "."
	}
	var taken []string
	for name := range strings.Lines(names) {
		name = strings.TrimSpace(name)
		name = strings.Replace(name, "project: ", "VM ", 1)
		taken = append(taken, strings.Replace(name, "disk: ", "disk ", 1))
	}
	return "They cannot be moved there, because these names are taken: " + strings.Join(taken, ", ") + "."
}

// changeDataDir asks what is to become of what is in the old data folder.
func (s *screen) changeDataDir(plan desktop.DataDirPlan) {
	problem := fluidui.NewProperty("")
	how := fluidui.NewProperty("move")
	leaves := "vmup no longer sees those VMs and disks, but they keep costing money."
	if plan.CannotMove != "" {
		how.Set("switch")
		leaves = inTheWay(plan.CannotMove) + " Left behind, vmup no longer sees them, but they keep costing money."
	}
	side := func(id, name string, c desktop.DataDirContents) el {
		value := []el{mono(id+"-path", fromHome(c.Dir)).Fluid()}
		if len(c.VMs) > 0 {
			value = append(value, small(id+"-vms", plural(len(c.VMs), "VM")+": "+someNames(c.VMs)).Fluid())
		}
		if len(c.Disks) > 0 {
			value = append(value, small(id+"-disks", plural(len(c.Disks), "disk")+": "+someNames(c.Disks)).Fluid())
		}
		if len(value) == 1 {
			value = append(value, small(id+"-none", "Nothing of vmup's is there."))
		}
		return fact(id, name, fluidui.FlexColumn(value...).ID(id+"-value").Gap(2)).Padding(space2, space3+2)
	}
	body := []el{fluidui.FlexColumn(withRules("dirs", []el{side("dir-from", "From", plan.From), side("dir-to", "To", plan.To)})...).ID("dirs").Fluid().
		Border(1, fluidui.Paint{Theme: fluidui.ColorBorder}).Radius(radiusCard).ClipContent()}
	if len(plan.From.VMs)+len(plan.From.Disks) > 0 {
		body = append(body,
			fluidui.NewRadioGroup(fluidui.RadioGroupProps{
				Options: []fluidui.Choice{
					{Value: "move", Text: "Move what is there along", Disabled: plan.CannotMove != ""},
					{Value: "switch", Text: "Leave it behind"},
				},
				Value:    how.Get(),
				OnChange: how.Set,
			}).ID("dir-how").AccessibleName("The VMs and disks in the old folder").Fluid(),
			small("dir-how-hint", "").Fluid().BindText(fluidui.Computed(how, func(h string) string {
				if h == "move" {
					return "vmup keeps managing your VMs and disks."
				}
				return leaves
			})))
	}
	s.openDialog("Change the data folder?", "", 480, append(body,
		s.problemText("dir-problem", problem),
		s.footer(button("dir-ok", "Change folder", 0, fluidui.Default, func() {
			move := how.Get() == "move"
			s.submit(problem, func() error { _, err := s.svc.SetDataDir(plan.To.Dir, move); return err }, func() {
				s.closeDialog()
				s.setting = nil
				s.go_(place{page: pageActivity})
			})
		})),
	)...)
}

// needsSetup is whether the window shows only what is left to set up.
func (s *screen) needsSetup() bool {
	p := s.state.Preflight
	return p != nil && !p.Ready && !s.nosetup && !(len(s.state.VMs) > 0 && p.GCloudInstalled && p.LoggedIn)
}

// login is the running login, or nil.
func (s *screen) login() *desktop.Op {
	return s.running(func(o desktop.Op) bool { return o.Login != "" })
}

// loginInputs is what is shown of the logins.
type loginInputs struct {
	op   desktop.Op // the one that runs, or else the last
	link string     // what to open in the browser for the running one
	why  string     // the last one failed
}

func (s *screen) logins() (in loginInputs) {
	if o := s.login(); o != nil {
		in.op, in.link = *o, loginLink(s.logs[o.ID])
	} else if i := slices.IndexFunc(s.state.Ops, func(o desktop.Op) bool { return o.Login != "" }); i >= 0 {
		if in.op = s.state.Ops[i]; in.op.Status == desktop.OpFailed {
			in.why = loginProblem(s.logs[in.op.ID])
		}
	}
	return in
}

// loginLink finds the address in what gcloud says, which it has opened in the
// browser if it could.
func loginLink(lines []desktop.Line) string {
	for _, l := range lines {
		if t := strings.TrimSpace(l.Text); strings.HasPrefix(t, "https://") && !strings.Contains(t, " ") {
			return t
		}
	}
	return ""
}

// loginProblem is the last error gcloud reported, without its own name for the
// command, or "".
func loginProblem(lines []desktop.Line) string {
	for _, l := range slices.Backward(lines) {
		if why, ok := strings.CutPrefix(strings.TrimSpace(l.Text), "ERROR: "); ok {
			if _, rest, named := strings.Cut(why, ") "); named && strings.HasPrefix(why, "(gcloud.") {
				why = rest
			}
			return why
		}
	}
	return ""
}

// checkAgain looks for gcloud after the user has installed it. If it is still not
// there, setup says so.
func (s *screen) checkAgain() {
	s.svc.Refresh()
	time.AfterFunc(300*time.Millisecond, func() { // by then the state says that it is looking
		s.post(func() { s.checked = true; s.render() })
	})
}

type setupInputs struct {
	pre        desktop.Preflight
	login      loginInputs
	refreshing bool
	checked    bool // the user has asked for another look at what is installed
	vms        int
	dark       bool
}

func (s *screen) renderSetup() {
	in := setupInputs{pre: *s.state.Preflight, refreshing: s.state.Refreshing, vms: len(s.state.VMs), dark: s.palette().dark,
		login: s.logins(), checked: s.checked}
	s.region("page", in, func() el { return s.setup(in) })
}

func (s *screen) setup(in setupInputs) el {
	next := 0 // the first step that is not done has the primary action
	for i, done := range []bool{in.pre.GCloudInstalled, in.pre.LoggedIn, in.pre.ADC} {
		if !done {
			next = i
			break
		}
	}
	p := s.palette()
	step := func(i int, done bool, title, description, problem string, actions ...el) el {
		id := fmt.Sprint("step-", i+1)
		var mark el
		if done {
			mark = icon(id+"-mark", lucide.CircleCheck, 22, p.ok).AccessibleName("Done")
			mark = semantics(mark, func(a *fluidui.AccessibilityOptions) { a.Role = fluidui.AccessibilityImage })
		} else {
			mark = fluidui.FlexRow(fluidui.Text(fmt.Sprint(i+1)).ID(id+"-number").FontSize(textSmall).Weight(600)).ID(id+"-mark").
				Size(22, 22).NoShrink().Center().Radius(11).Border(1.5, fluidui.Paint{Theme: fluidui.ColorMutedForeground})
		}
		words := []el{text(id+"-title", title).Weight(600)}
		if !done {
			words = append(words, small(id+"-text", description).Fluid())
			if i == next && problem != "" {
				words = append(words, small(id+"-problem", problem).Color(p.bad).Fluid())
			}
			if i == next {
				words = append(words, fluidui.FlexRow(actions...).ID(id+"-actions").Gap(space2).Align(fluidui.AlignCenter).Margin(space2, 0, 0, 0))
			}
		}
		return row(id, mark, fluidui.FlexColumn(words...).ID(id+"-words").Gap(2).Grow(1).Basis(px(0)).MinWidth(px(0))).
			Padding(space4).Align(fluidui.AlignStart)
	}
	missing := ""
	if in.checked && !in.refreshing {
		missing = "gcloud is still not found. Let its installer add it to your PATH, and finish it before you check again."
	}
	login := func(kind core.AuthKind) (problem string, actions []el) {
		actions = s.loginButtons(kind, in.login, fluidui.Default)
		if o := in.login.op; o.Status == desktop.OpFailed && o.Login == kind {
			problem = strings.TrimSpace("The login did not finish. " + in.login.why)
			actions = append(actions, button("setup-log", "Show log", 0, fluidui.Ghost, func() { s.showLog(o) }))
		}
		return problem, actions
	}
	cliProblem, cliActions := login(core.AuthLogin)
	adcProblem, adcActions := login(core.AuthADC)
	steps := []el{
		step(0, in.pre.GCloudInstalled, "Install the gcloud command line", "Follow Google's instructions, then check again.", missing,
			button("setup-install", "Open instructions", lucide.ExternalLink, fluidui.Default, func() { s.do("Could not open the browser", s.svc.OpenInstallPage) }),
			button("setup-check", "Check again", 0, fluidui.Outline, s.checkAgain).Disabled(in.refreshing)),
		step(1, in.pre.LoggedIn, "Log in to Google Cloud", "To list, start and stop VMs, and to open tunnels to them.", cliProblem, cliActions...),
		step(2, in.pre.ADC, "Let Terraform use your account", "A second login. Terraform needs it to create and change VMs.", adcProblem, adcActions...),
	}
	later := "Set up later"
	if in.vms > 0 {
		later = "Show my VMs anyway"
	}
	return fluidui.FlexColumn(fluidui.FlexColumn(
		fluidui.Text("Connect to Google Cloud").ID("setup-title").FontSize(textLarge).Weight(600),
		text("setup-text", "vmup runs VMs in your own Google Cloud projects. It takes three steps, once.").Muted().Margin(0, 0, space4, 0),
		fluidui.FlexColumn(withRules("steps", steps)...).ID("steps").Fluid().
			Background(fluidui.Paint{Theme: fluidui.ColorCard}).Border(1, fluidui.Paint{Theme: fluidui.ColorBorder}).Radius(radiusCard),
		button("setup-skip", later, 0, fluidui.Ghost, func() { s.nosetup = true; s.render() }),
	).ID("setup").Gap(space2).Width(px(480)).Align(fluidui.AlignCenter)).Fill().Center()
}

// loginButtons start a login, or stop the one that waits for the browser.
func (s *screen) loginButtons(kind core.AuthKind, login loginInputs, v fluidui.Variant) []el {
	busy := login.op.Status == desktop.OpRunning
	if o := login.op; busy && o.Login == kind {
		waiting := []el{
			fluidui.NewSpinner().ID("login-spinner").Size(16, 16).NoShrink(),
			text("login-waiting", "Continue in your browser…").NoShrink(),
			button("login-cancel", "Cancel", 0, fluidui.Outline, func() { s.svc.Cancel(o.ID) }).Disabled(o.Cancelling),
		}
		if login.link != "" {
			waiting = append(waiting, button("login-link", "Copy link", 0, fluidui.Ghost, func() { s.copy(login.link) }).
				WithTooltip("If your browser did not open, open this link in it"))
		}
		return waiting
	}
	return []el{button("login", "Log in", lucide.LogIn, v, func() {
		s.start("Could not log in", func() (int, error) { return s.svc.Login(kind) })
	}).Disabled(busy)}
}

type noticeInputs struct {
	pre   desktop.Preflight
	login loginInputs
	dark  bool
}

// noticed is whether the banner about a missing login is shown.
func (s *screen) noticed() bool {
	p := s.state.Preflight
	return p != nil && !p.Ready && !s.needsSetup() && !s.zen
}

// afterLogin adds how the last login ended to what the banner says about the one
// that is missing. There is no other message about it.
func afterLogin(last desktop.Op, missing core.AuthKind, what string) string {
	switch {
	case last.Status == desktop.OpDone && last.Login != missing:
		return finished(last.Title) + ". " + what
	case last.Status == desktop.OpFailed && last.Login == missing:
		return "The login did not finish. " + what
	}
	return what
}

// renderNotice reminds of a login that is missing, above every page.
func (s *screen) renderNotice() {
	in := noticeInputs{dark: s.palette().dark, pre: desktop.Preflight{Ready: true}, login: s.logins()}
	if p := s.state.Preflight; p != nil {
		in.pre = *p
	}
	s.region("notice", in, func() el {
		if in.pre.Ready {
			return fluidui.FlexRow()
		}
		missing := core.AuthADC
		if !in.pre.LoggedIn {
			missing = core.AuthLogin
		}
		what, actions := "", []el(nil)
		switch {
		case !in.pre.GCloudInstalled:
			what = "The gcloud command line is not installed, so VMs cannot be reached."
			actions = []el{button("notice-install", "Open instructions", lucide.ExternalLink, fluidui.Outline, func() { s.do("Could not open the browser", s.svc.OpenInstallPage) })}
		case !in.pre.LoggedIn:
			what, actions = "You are not logged in to Google Cloud, so VMs cannot be reached.", s.loginButtons(core.AuthLogin, in.login, fluidui.Outline)
		default:
			what, actions = "To create or change VMs, let Terraform use your account too.", s.loginButtons(core.AuthADC, in.login, fluidui.Outline)
		}
		if o := in.login.op; o.Status == desktop.OpFailed && o.Login == missing {
			actions = append([]el{button("notice-log", "Show log", 0, fluidui.Ghost, func() { s.showLog(o) })}, actions...)
		}
		p := s.palette()
		return fluidui.FlexRow(append([]el{
			icon("notice-icon", lucide.TriangleAlert, 16, p.warn),
			text("notice-text", afterLogin(in.login.op, missing, what)).Grow(1).Basis(px(0)).MinWidth(px(0)),
		}, actions...)...).Align(fluidui.AlignCenter).Gap(space3).Padding(6, space6).Fluid().Background(fluidui.Solid(p.warnWash))
	})
}

func (s *screen) copy(value string) {
	if value != "" && !s.setClipboard(value) {
		s.toast("Could not copy", "", fluidui.Destructive)
	}
}
