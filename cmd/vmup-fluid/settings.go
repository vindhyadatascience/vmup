//go:build !linux || desktop

package main

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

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
	images, dir               *fluidui.Property[string]
	terminal, theme           *fluidui.Property[string]
	imagesProblem, dirProblem *fluidui.Property[string]
}

func (s *screen) renderSettings() {
	set := s.state.Settings
	if s.setting == nil {
		s.setting = &settingsForm{images: fluidui.NewProperty(set.ImageProject), dir: fluidui.NewProperty(set.DataDir),
			terminal: fluidui.NewProperty(cmp.Or(set.Terminal, automatic)), theme: fluidui.NewProperty(s.theming.mode),
			imagesProblem: fluidui.NewProperty(""), dirProblem: fluidui.NewProperty("")}
	}
	s.region("page", []any{"settings", set, s.palette().dark, s.compact(), s.wide()}, func() el { return s.settingsPage(set, s.setting) })
}

func (s *screen) settingsPage(set desktop.Settings, f *settingsForm) el {
	card := func(id, title string, children ...el) el { return formCard(id, title, space3, children...) }
	save := func(p *fluidui.Property[string], saved string) func(string) bool {
		return func(t string) bool { return strings.TrimSpace(t) != saved }
	}

	theme := field("set-theme", "Theme", "", fluidui.Select().Options([]fluidui.SelectOption{
		{Value: "system", Label: "Same as the computer"}, {Value: "light", Label: "Light"}, {Value: "dark", Label: "Dark"},
	}).BindValue(f.theme).OnChange(func(mode string) {
		s.post(func() { s.theming.mode = mode; s.theming.apply(); s.render() })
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
			s.do("Could not save the terminal", func() error { return s.svc.SetTerminal(id) })
		}))

	images := fluidui.FlexRow(
		field("set-images", "Image project", "A Google Cloud project whose images are offered first for a new VM. Leave it empty for the public ones only.",
			fluidui.Input().Placeholder("None").BindValue(f.images)).Grow(1).Basis(px(0)).MinWidth(px(0)),
		button("set-images-save", "Save", 0, fluidui.Outline, func() {
			f.imagesProblem.Set("")
			go func() {
				if err := s.svc.SetImageProject(f.images.Get()); err != nil {
					f.imagesProblem.Set(sentence(err.Error()))
				}
			}()
		}).Margin(28, 0, 0, 0).BindEnabled(fluidui.Computed(f.images, save(f.images, set.ImageProject))),
	).ID("set-images-row").Gap(space2).Align(fluidui.AlignStart).Fluid()

	dir := fluidui.FlexRow(
		field("set-dir", "Data folder", "The configuration and Terraform state of your VMs and disks. The vmup command line uses it too.",
			fluidui.Input().Placeholder(set.DefaultDataDir).BindValue(f.dir)).Grow(1).Basis(px(0)).MinWidth(px(0)),
		button("set-dir-pick", "Folder…", 0, fluidui.Outline, func() {
			go func() {
				if p, err := s.pickPath(true, f.dir.Get()); err == nil && p != "" {
					f.dir.Set(p)
				}
			}()
		}).Margin(28, 0, 0, 0),
		button("set-dir-save", "Change…", 0, fluidui.Outline, func() { s.planDataDir(f) }).
			Margin(28, 0, 0, 0).BindEnabled(fluidui.Computed(f.dir, save(f.dir, set.DataDir))),
	).ID("set-dir-row").Gap(space2).Align(fluidui.AlignStart).Fluid()

	return scrollRegion("page", s.formColumns(), append(s.twoColumns("set-columns",
		[]el{card("set-look", "Appearance", theme), card("set-terminals", "Terminals", outside)},
		[]el{card("set-vms", "New VMs", images, s.problemText("set-images-problem", f.imagesProblem)),
			card("set-data", "Data", dir, s.problemText("set-dir-problem", f.dirProblem))},
	), small("set-version", "vmup "+version))...)
}

func automaticTerminal(set desktop.Settings) string {
	if set.AutomaticTerminal == "" {
		return "Automatic"
	}
	return "Automatic (" + set.AutomaticTerminal + ")"
}

func (s *screen) planDataDir(f *settingsForm) {
	f.dirProblem.Set("")
	dir := f.dir.Get()
	go func() {
		plan, err := s.svc.PlanDataDir(dir)
		s.post(func() {
			if err != nil {
				f.dirProblem.Set(sentence(err.Error()))
				return
			}
			s.changeDataDir(plan)
		})
	}()
}

// changeDataDir asks what is to become of what is in the old data folder.
func (s *screen) changeDataDir(plan desktop.DataDirPlan) {
	problem := fluidui.NewProperty("")
	how := fluidui.NewProperty("move")
	moves := "vmup keeps managing your VMs and disks."
	leaves := "vmup no longer sees those VMs and disks, but they keep costing money."
	if plan.CannotMove != "" {
		how.Set("switch")
		leaves = "They cannot be moved there: " + plan.CannotMove + ". " + sentence(leaves)
	}
	contents := func(c desktop.DataDirContents) string {
		if len(c.VMs)+len(c.Disks) == 0 {
			return "nothing of vmup's"
		}
		return plural(len(c.VMs), "VM") + ", " + plural(len(c.Disks), "disk")
	}
	s.openDialog("Change the data folder?", "", 480,
		fluidui.FlexColumn(withRules("dirs", []el{
			fact("dir-from", "From", fluidui.FlexColumn(mono("dir-from-path", plan.From.Dir).Truncate(), small("dir-from-has", "Has "+contents(plan.From))).ID("dir-from-value")),
			fact("dir-to", "To", fluidui.FlexColumn(mono("dir-to-path", plan.To.Dir).Truncate(), small("dir-to-has", "Has "+contents(plan.To))).ID("dir-to-value")),
		})...).ID("dirs").Fluid().Border(1, fluidui.Paint{Theme: fluidui.ColorBorder}).Radius(radiusCard).ClipContent(),
		fluidui.NewRadioGroup(fluidui.RadioGroupProps{
			Options: []fluidui.Choice{
				{Value: "move", Text: "Move what is there along", Disabled: plan.CannotMove != ""},
				{Value: "switch", Text: "Leave it behind"},
			},
			Value:    how.Get(),
			OnChange: how.Set,
		}).ID("dir-how").Fluid(),
		small("dir-how-hint", "").BindText(fluidui.Computed(how, func(h string) string {
			if h == "move" {
				return moves
			}
			return leaves
		})),
		s.problemText("dir-problem", problem),
		s.footer(button("dir-ok", "Change folder", 0, fluidui.Default, func() {
			move := how.Get() == "move"
			s.submit(problem, func() error { _, err := s.svc.SetDataDir(plan.To.Dir, move); return err }, func() {
				s.closeDialog()
				s.setting = nil
				s.go_(place{page: pageActivity})
			})
		})),
	)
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

type setupInputs struct {
	pre        desktop.Preflight
	login      desktop.Op
	refreshing bool
	vms        int
	dark       bool
}

func (s *screen) renderSetup() {
	in := setupInputs{pre: *s.state.Preflight, refreshing: s.state.Refreshing, vms: len(s.state.VMs), dark: s.palette().dark}
	if o := s.login(); o != nil {
		in.login = *o
	}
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
	step := func(i int, done bool, title, description string, actions ...el) el {
		id := fmt.Sprint("step-", i+1)
		var mark el
		if done {
			mark = icon(id+"-mark", lucide.CircleCheck, 22, s.palette().ok)
		} else {
			mark = fluidui.FlexRow(fluidui.Text(fmt.Sprint(i+1)).ID(id+"-number").FontSize(textSmall).Weight(600)).ID(id+"-mark").
				Size(22, 22).NoShrink().Center().Radius(11).Border(1.5, fluidui.Paint{Theme: fluidui.ColorMutedForeground})
		}
		words := []el{text(id+"-title", title).Weight(600)}
		if !done {
			words = append(words, small(id+"-text", description))
			if len(actions) > 0 && i == next {
				words = append(words, fluidui.FlexRow(actions...).ID(id+"-actions").Gap(space2).Align(fluidui.AlignCenter).Margin(space2, 0, 0, 0))
			}
		}
		return row(id, mark, fluidui.FlexColumn(words...).ID(id+"-words").Gap(2).Grow(1).Basis(px(0)).MinWidth(px(0))).
			Padding(space4).Align(fluidui.AlignStart)
	}
	steps := []el{
		step(0, in.pre.GCloudInstalled, "Install the gcloud command line", "Follow Google's instructions, then check again.",
			button("setup-install", "Open instructions", lucide.ExternalLink, fluidui.Default, func() { s.do("Could not open the browser", s.svc.OpenInstallPage) }),
			button("setup-check", "Check again", 0, fluidui.Outline, s.svc.Refresh).Disabled(in.refreshing)),
		step(1, in.pre.LoggedIn, "Log in to Google Cloud", "To list, start and stop VMs, and to open tunnels to them.", s.loginButtons(core.AuthLogin, in.login, fluidui.Default)...),
		step(2, in.pre.ADC, "Let Terraform use your account", "A second login. Terraform needs it to create and change VMs.", s.loginButtons(core.AuthADC, in.login, fluidui.Default)...),
	}
	var skip []el
	if in.vms > 0 {
		skip = append(skip, fluidui.FlexRow(button("setup-skip", "Show my VMs anyway", 0, fluidui.Ghost, func() { s.nosetup = true; s.render() })).ID("setup-skip-row").Justify(fluidui.JustifyCenter).Fluid())
	}
	return fluidui.FlexColumn(fluidui.FlexColumn(append([]el{
		fluidui.Text("Connect to Google Cloud").ID("setup-title").FontSize(textLarge).Weight(600),
		text("setup-text", "vmup runs VMs in your own Google Cloud projects. It takes three steps, once.").Muted().Margin(0, 0, space4, 0),
		fluidui.FlexColumn(withRules("steps", steps)...).ID("steps").Fluid().
			Background(fluidui.Paint{Theme: fluidui.ColorCard}).Border(1, fluidui.Paint{Theme: fluidui.ColorBorder}).Radius(radiusCard),
	}, skip...)...).ID("setup").Gap(space2).Width(px(480)).Align(fluidui.AlignCenter)).Fill().Center()
}

// loginButtons start a login, or stop the one that waits for the browser.
func (s *screen) loginButtons(kind core.AuthKind, login desktop.Op, v fluidui.Variant) []el {
	if login.ID != 0 && login.Login == kind {
		return []el{
			fluidui.NewSpinner().ID("login-spinner").Size(16, 16).NoShrink(),
			text("login-waiting", "Continue in your browser…"),
			button("login-cancel", "Cancel", 0, fluidui.Outline, func() { s.svc.Cancel(login.ID) }).Disabled(login.Cancelling),
		}
	}
	return []el{button("login", "Log in", lucide.LogIn, v, func() {
		s.start("Could not log in", func() (int, error) { return s.svc.Login(kind) })
	}).Disabled(login.ID != 0)}
}

type noticeInputs struct {
	pre   desktop.Preflight
	login desktop.Op // the one that runs, or else the last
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
	in := noticeInputs{dark: s.palette().dark, pre: desktop.Preflight{Ready: true}}
	if p := s.state.Preflight; p != nil {
		in.pre = *p
	}
	if o := s.login(); o != nil {
		in.login = *o
	} else if i := slices.IndexFunc(s.state.Ops, func(o desktop.Op) bool { return o.Login != "" }); i >= 0 {
		in.login = s.state.Ops[i]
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
		running := in.login
		if running.Status != desktop.OpRunning {
			running = desktop.Op{}
		}
		switch {
		case !in.pre.GCloudInstalled:
			what = "The gcloud command line is not installed, so VMs cannot be reached."
			actions = []el{button("notice-install", "Open instructions", lucide.ExternalLink, fluidui.Outline, func() { s.do("Could not open the browser", s.svc.OpenInstallPage) })}
		case !in.pre.LoggedIn:
			what, actions = "You are not logged in to Google Cloud, so VMs cannot be reached.", s.loginButtons(core.AuthLogin, running, fluidui.Outline)
		default:
			what, actions = "To create or change VMs, let Terraform use your account too.", s.loginButtons(core.AuthADC, running, fluidui.Outline)
		}
		if in.login.Status == desktop.OpFailed && in.login.Login == missing {
			actions = append([]el{button("notice-log", "Show log", 0, fluidui.Ghost, func() { s.op[""] = in.login.ID; s.go_(place{page: pageActivity}) })}, actions...)
		}
		p := s.palette()
		return fluidui.FlexRow(append([]el{
			icon("notice-icon", lucide.TriangleAlert, 16, p.warn),
			text("notice-text", afterLogin(in.login, missing, what)).Grow(1).Basis(px(0)).MinWidth(px(0)),
		}, actions...)...).Align(fluidui.AlignCenter).Gap(space3).Padding(6, space6).Fluid().Background(fluidui.Solid(p.warnWash))
	})
}

func (s *screen) copy(value string) {
	if value != "" && !s.setClipboard(value) {
		s.toast("Could not copy", "", fluidui.Destructive)
	}
}
