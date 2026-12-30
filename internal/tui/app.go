package tui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/huh"

	"github.com/vindhyadatascience/vmup/internal/config"
	"github.com/vindhyadatascience/vmup/internal/core"
)

type App struct {
	screen    screen
	activeTab tab
	config    configModel
	progress  progressModel
	status    statusModel
	vmlist    vmListModel
	disklist  diskListModel

	// State
	activeConfig config.Config
	core         *core.Core
	program      *tea.Program

	// Background operation tracking
	bgRunning   bool
	bgTitle     string
	bgSourceTab tab
	retry       tea.Cmd // the running operation, to start again after a login

	// Edit mode
	editMode bool

	// For confirmation prompts
	confirmForm      *huh.Form
	vmPlan           *core.VMPlan // what the VM form would do; nil until known
	vmPlanErr        error
	confirmValue     *bool
	confirmNameValue *string

	// File transfer state
	transferForm   transferFormModel
	transferTunnel transferTunnelModel

	// Disk operation state
	diskForm       diskFormModel
	diskImport     diskImportModel
	diskResize     diskResizeModel
	diskAttach     diskAttachModel
	diskMountOpts  diskMountOptionsModel
	diskDetachVM   diskDetachFromVMModel
	activeDisk     diskEntry
	lastAttachOpts diskAttachDoneMsg
	detachInstance *string

	// Settings
	settings settingsModel

	// Command palette
	cmdPalette cmdPaletteModel

	// Animated gradient (shared across tabs)
	gradientOffset int

	width, height int
}

// NewApp returns the TUI, driving c. It takes over c's Confirm (and, in
// SetProgram, its Events).
func NewApp(c *core.Core) *App {
	// The screens leading up to an operation have already asked.
	c.Confirm = func(core.Question) bool { return true }
	return &App{
		screen:    screenMain,
		activeTab: tabInstances,
		vmlist:    newVMListModel(c),
		disklist:  newDiskListModel(c),
		core:      c,
	}
}

// Cleanup releases resources that should not outlive the vmup process.
// Service tunnels deliberately survive (recoverTunnels reattaches to them on the
// next run); transfer tunnels are scoped to one task and would otherwise linger
// holding the local port the next transfer wants.
func (a *App) Cleanup() {
	a.core.CloseTransferTunnels()
}

func (a *App) SetProgram(p *tea.Program) {
	a.program = p
	a.core.Events = func(e core.Event) {
		if out, ok := e.(core.Output); ok && out.Replace {
			p.Send(logReplaceLineMsg(out.Line))
			return
		}
		p.Send(logLineMsg(e.String()))
	}
}

func (a App) Init() tea.Cmd {
	return tea.Batch(a.vmlist.Init(), a.disklist.Init(), logoTick(), checkForUpdate(Version))
}

func (a App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	// Ctrl+D force quit — always works, regardless of screen or filter state
	if keyMsg, ok := msg.(tea.KeyMsg); ok && keyMsg.String() == "ctrl+d" {
		return a, tea.Quit
	}

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		a.width = msg.Width
		a.height = msg.Height
		if a.cmdPalette.active {
			a.cmdPalette.width = msg.Width
		}
		// Propagate to both tab models so they have correct dimensions
		var vmCmd, diskCmd tea.Cmd
		a.vmlist, vmCmd = a.vmlist.Update(msg)
		a.disklist, diskCmd = a.disklist.Update(msg)
		return a, tea.Batch(vmCmd, diskCmd)
	case logoTickMsg:
		a.gradientOffset++
		return a, logoTick()
	case vmListLoadedMsg:
		// Always deliver to vmlist regardless of active tab/screen
		a.vmlist, _ = a.vmlist.Update(msg)
		if a.cmdPalette.active && a.activeTab == tabInstances {
			a.cmdPalette.Rebuild(vmPaletteCommands(a.vmlist.vms, a.vmlist.cursor, a.bgRunning, a.progress.done))
		}
		return a, nil
	case diskListLoadedMsg:
		// Always deliver to disklist regardless of active tab/screen
		a.disklist, _ = a.disklist.Update(msg)
		if a.cmdPalette.active && a.activeTab == tabDataDisks {
			a.cmdPalette.Rebuild(diskPaletteCommands(a.disklist.disks, a.disklist.cursor, a.bgRunning, a.progress.done))
		}
		return a, nil
	case updateCheckedMsg:
		// Only ever sets a badge. Nothing is opened or interrupted: this
		// arrives up to ten seconds after launch, by which time the user may
		// be anywhere, and stealing the screen then would be hostile.
		updateAvailable = msg.latest
		if a.cmdPalette.active {
			switch a.activeTab {
			case tabInstances:
				a.cmdPalette.Rebuild(vmPaletteCommands(a.vmlist.vms, a.vmlist.cursor, a.bgRunning, a.progress.done))
			case tabDataDisks:
				a.cmdPalette.Rebuild(diskPaletteCommands(a.disklist.disks, a.disklist.cursor, a.bgRunning, a.progress.done))
			}
		}
		return a, nil
	case resizeDoneMsg:
		// Always deliver resize debounce to vmlist
		a.vmlist, _ = a.vmlist.Update(msg)
		return a, nil
	case diskLayoutDoneMsg:
		// Always deliver resize debounce to disklist
		a.disklist, _ = a.disklist.Update(msg)
		return a, nil
	case cmdPaletteExecMsg:
		paletteInput := msg.input
		a.cmdPalette.Close()
		// Call action synchronously to check if it's a filter with args
		result := msg.action()
		if _, ok := result.(cmdPaletteFilterMsg); ok {
			// Extract args after the "filter" command name
			args := strings.TrimSpace(paletteInput)
			if strings.HasPrefix(args, "filter") {
				args = strings.TrimSpace(args[len("filter"):])
			} else {
				args = "" // partial match like "fil" — no args
			}
			return a, func() tea.Msg { return cmdPaletteFilterMsg{args: args} }
		}
		return a, func() tea.Msg { return result }
	case terminalOpenedMsg:
		a.vmlist.flashMsg = "Connecting in " + msg.name
		a.vmlist.flashIsError = msg.err != nil
		if msg.err != nil {
			a.vmlist.flashMsg = msg.err.Error()
		}
		return a, nil
	case cmdPaletteFilterMsg:
		a.applyFilterArgs(msg.args)
		return a, nil
	case cmdPaletteSwitchTabMsg:
		if a.activeTab == tabInstances {
			a.activeTab = tabDataDisks
		} else {
			a.activeTab = tabInstances
		}
		return a, nil
	case cmdPaletteRefreshMsg:
		if msg.tab == tabInstances {
			a.vmlist.loading = true
			a.vmlist.refreshStart = time.Now()
			return a, tea.Batch(a.vmlist.load, a.vmlist.spinner.Tick)
		}
		a.disklist.loading = true
		a.disklist.refreshStart = time.Now()
		return a, tea.Batch(a.disklist.load, a.disklist.spinner.Tick)
	case cmdPaletteProgressMsg:
		if a.bgRunning {
			a.screen = screenProgress
			return a, a.progress.spinner.Tick
		}
		if a.progress.done {
			a.screen = screenProgress
			return a, nil
		}
		return a, nil
	case cmdPaletteSettingsMsg:
		a.settings = newSettingsModel(a.width)
		a.screen = screenSettings
		return a, a.settings.Init()
	case cmdPaletteUpdateMsg:
		a.screen = screenUpdateInfo
		return a, nil
	}

	// Command palette — capture all keys when active
	if a.screen == screenMain && a.cmdPalette.active {
		if _, ok := msg.(tea.KeyMsg); ok {
			var cmd tea.Cmd
			a.cmdPalette, cmd = a.cmdPalette.Update(msg)
			return a, cmd
		}
	}

	// Tab switching — only on main screen
	if a.screen == screenMain {
		if keyMsg, ok := msg.(tea.KeyMsg); ok {
			// When filter input is active, skip all app-level key interception
			isFilterActive := (a.activeTab == tabInstances && a.vmlist.filterActive) ||
				(a.activeTab == tabDataDisks && a.disklist.filterActive)
			if !isFilterActive {
				switch keyMsg.String() {
				case ":":
					a.vmlist.showHelp = false
					a.disklist.showHelp = false
					var commands []paletteCommand
					switch a.activeTab {
					case tabInstances:
						commands = vmPaletteCommands(a.vmlist.vms, a.vmlist.cursor, a.bgRunning, a.progress.done)
					case tabDataDisks:
						commands = diskPaletteCommands(a.disklist.disks, a.disklist.cursor, a.bgRunning, a.progress.done)
					}
					a.cmdPalette.Open(commands, a.width)
					return a, nil
				case "/":
					a.vmlist.showHelp = false
					a.disklist.showHelp = false
					switch a.activeTab {
					case tabInstances:
						a.vmlist.filterActive = true
						a.vmlist.savedFilterProp = a.vmlist.filterProp
						a.vmlist.savedFilterValue = a.vmlist.filterValue
						if a.vmlist.hasFilter() {
							a.vmlist.filterInput = strings.TrimSpace(a.vmlist.filterProp + " " + a.vmlist.filterValue)
						} else {
							a.vmlist.filterInput = ""
						}
						// Suspend filter to show full list while editing
						a.vmlist.filteredIndices = nil
						a.vmlist.cursor = 0
						a.vmlist.scrollTop = 0
						a.vmlist.adjustScroll()
					case tabDataDisks:
						a.disklist.filterActive = true
						a.disklist.savedFilterProp = a.disklist.filterProp
						a.disklist.savedFilterValue = a.disklist.filterValue
						if a.disklist.hasFilter() {
							a.disklist.filterInput = strings.TrimSpace(a.disklist.filterProp + " " + a.disklist.filterValue)
						} else {
							a.disklist.filterInput = ""
						}
						// Suspend filter to show full list while editing
						a.disklist.filteredIndices = nil
						a.disklist.cursor = 0
						a.disklist.scrollTop = 0
						a.disklist.adjustScroll()
					}
					return a, nil
				case "tab", "right", "l":
					if a.activeTab < tabDataDisks {
						a.activeTab++
					}
					return a, nil
				case "shift+tab", "left", "h":
					if a.activeTab > tabInstances {
						a.activeTab--
					}
					return a, nil
				case "1":
					a.activeTab = tabInstances
					return a, nil
				case "2":
					a.activeTab = tabDataDisks
					return a, nil
				}

				// Intercept ',' key for settings screen (blocked during background ops)
				if keyMsg.String() == "," && !a.bgRunning {
					a.settings = newSettingsModel(a.width)
					a.screen = screenSettings
					return a, a.settings.Init()
				}

				// Intercept 'u' for update information. Safe during a
				// background operation: it only shows text.
				if keyMsg.String() == "u" {
					a.screen = screenUpdateInfo
					return a, nil
				}

				// Intercept 'p' key for progress viewing regardless of active tab
				if keyMsg.String() == "p" {
					if a.bgRunning {
						a.screen = screenProgress
						return a, a.progress.spinner.Tick
					}
					if a.progress.done {
						a.screen = screenProgress
						return a, nil
					}
				}
			}
		}
	}

	// Always clear bgRunning when an operation finishes.
	if _, ok := msg.(progressDoneMsg); ok {
		a.bgRunning = false
	}

	// When a background op is running and we are NOT on the progress screen,
	// keep the progress model updated so it stays current if the user returns.
	var bgCmd tea.Cmd
	if a.screen != screenProgress {
		switch msg.(type) {
		case logLineMsg:
			a.progress, _ = a.progress.Update(msg)
			return a, nil

		case progressDoneMsg:
			doneMsg := msg.(progressDoneMsg)
			a.progress, _ = a.progress.Update(msg)
			if a.screen == screenMain {
				if a.bgSourceTab == tabInstances {
					if doneMsg.err != nil {
						a.vmlist.flashMsg = fmt.Sprintf("%s failed: %v", a.bgTitle, doneMsg.err)
						a.vmlist.flashIsError = true
					} else {
						a.vmlist.flashMsg = fmt.Sprintf("%s complete!", a.bgTitle)
						a.vmlist.flashIsError = false
					}
					if a.progress.title == "Destroying VM..." && doneMsg.err == nil {
						a.activeConfig = config.Config{}
					}
					// Refresh VM list
					a.vmlist.loading = true
					a.vmlist.refreshStart = time.Now()
					return a, tea.Batch(a.vmlist.load, a.vmlist.spinner.Tick)
				} else if a.bgSourceTab == tabDataDisks {
					if doneMsg.err != nil {
						a.disklist.flashMsg = fmt.Sprintf("%s failed: %v", a.bgTitle, doneMsg.err)
						a.disklist.flashIsError = true
					} else {
						a.disklist.flashMsg = fmt.Sprintf("%s complete!", a.bgTitle)
						a.disklist.flashIsError = false
					}
					// Refresh both lists (disk ops affect VM attachment display)
					a.disklist.loading = true
					a.disklist.refreshStart = time.Now()
					a.vmlist.loading = true
					a.vmlist.refreshStart = time.Now()
					return a, tea.Batch(a.disklist.load, a.disklist.spinner.Tick, a.vmlist.load, a.vmlist.spinner.Tick)
				}
			}
			return a, nil

		case spinner.TickMsg:
			if a.bgRunning {
				a.progress, bgCmd = a.progress.Update(msg)
			}
		}
	}

	// A transfer tunnel is up: leave the progress screen and show the commands.
	if msg, ok := msg.(transferTunnelReadyMsg); ok {
		a.bgRunning = false
		a.transferTunnel = newTransferTunnelModel(msg.tunnel)
		a.screen = screenTransferTunnel
		return a, nil
	}

	// Handle auth needed: suspend TUI and run gcloud auth interactively
	if msg, ok := msg.(authNeededMsg); ok {
		a.progress.lines = append(a.progress.lines, infoStyle.Render("Authentication required. Launching gcloud auth..."))
		a.progress.viewport.SetContent(strings.Join(a.progress.lines, "\n"))
		a.progress.viewport.GotoBottom()
		return a, tea.ExecProcess(core.LoginCommand(core.AuthKind(msg.kind)), func(err error) tea.Msg {
			if err != nil {
				return progressDoneMsg{err: fmt.Errorf("authentication failed: %w", err)}
			}
			return authRetryMsg{}
		})
	}

	// After successful auth, re-dispatch the pending operation
	if _, ok := msg.(authRetryMsg); ok {
		return a, a.retry
	}

	// Normal screen routing
	var model tea.Model
	var cmd tea.Cmd

	switch a.screen {
	case screenConfig:
		model, cmd = a.updateConfig(msg)
	case screenProgress:
		model, cmd = a.updateProgress(msg)
	case screenStatus:
		model, cmd = a.updateStatus(msg)
	case screenTransfer:
		model, cmd = a.updateTransfer(msg)
	case screenTransferTunnel:
		model, cmd = a.updateTransferTunnel(msg)
	case screenConfirmDestroy:
		model, cmd = a.updateConfirmDestroy(msg)
	case screenConfirmDestroyName:
		model, cmd = a.updateConfirmDestroyName(msg)
	case screenConfirmStopVM:
		model, cmd = a.updateConfirmStopVM(msg)
	case screenConfirmStopAll:
		model, cmd = a.updateConfirmStopAll(msg)
	case screenConfirmCreate:
		model, cmd = a.updateConfirmCreate(msg)
	case screenDiskCreate:
		model, cmd = a.updateDiskCreate(msg)
	case screenDiskImport:
		model, cmd = a.updateDiskImportScreen(msg)
	case screenDiskConfirmDelete:
		model, cmd = a.updateDiskConfirmDelete(msg)
	case screenDiskConfirmDeleteName:
		model, cmd = a.updateDiskConfirmDeleteName(msg)
	case screenDiskResize:
		model, cmd = a.updateDiskResizeScreen(msg)
	case screenDiskAttach:
		model, cmd = a.updateDiskAttachScreen(msg)
	case screenDiskAttachConfirm:
		model, cmd = a.updateDiskAttachConfirm(msg)
	case screenDiskMountOptions:
		model, cmd = a.updateDiskMountOptionsScreen(msg)
	case screenDiskDetach:
		model, cmd = a.updateDiskDetachScreen(msg)
	case screenDiskDetachFromVM:
		model, cmd = a.updateDiskDetachFromVMScreen(msg)
	case screenSettings:
		model, cmd = a.updateSettings(msg)
	case screenUpdateInfo:
		if keyMsg, ok := msg.(tea.KeyMsg); ok {
			switch keyMsg.String() {
			case "esc", "q", "enter":
				a.screen = screenMain
			}
		}
		return a, nil
	case screenMain:
		// Forward spinner ticks to non-active tab if it's loading,
		// so its spinner keeps running and doesn't freeze.
		var crossTabCmd tea.Cmd
		if _, ok := msg.(spinner.TickMsg); ok {
			if a.activeTab != tabInstances && a.vmlist.loading {
				a.vmlist, crossTabCmd = a.vmlist.Update(msg)
			}
			if a.activeTab != tabDataDisks && a.disklist.loading {
				var dCmd tea.Cmd
				a.disklist, dCmd = a.disklist.Update(msg)
				crossTabCmd = tea.Batch(crossTabCmd, dCmd)
			}
		}

		switch a.activeTab {
		case tabInstances:
			model, cmd = a.updateVMList(msg)
		case tabDataDisks:
			model, cmd = a.updateDiskList(msg)
		default:
			model, cmd = a.updateVMList(msg)
		}

		if crossTabCmd != nil {
			cmd = tea.Batch(cmd, crossTabCmd)
		}
	default:
		model = a
	}

	if bgCmd != nil {
		return model, tea.Batch(cmd, bgCmd)
	}
	return model, cmd
}

func (a App) View() string {
	switch a.screen {
	case screenConfig:
		return a.config.View()
	case screenProgress:
		return a.progress.View()
	case screenStatus:
		return a.status.View()
	case screenConfirmDestroy:
		return a.viewConfirmDestroy()
	case screenConfirmDestroyName:
		return a.viewConfirmDestroyName()
	case screenConfirmStopVM:
		return a.viewConfirmStopVM()
	case screenConfirmStopAll:
		return a.viewConfirmStopAll()
	case screenConfirmCreate:
		return a.viewConfirmCreate()
	case screenTransfer:
		return a.transferForm.View()
	case screenTransferTunnel:
		return a.transferTunnel.View()
	case screenDiskCreate:
		return a.diskForm.View()
	case screenDiskImport:
		return a.diskImport.View()
	case screenDiskConfirmDelete:
		return a.viewDiskConfirmDelete()
	case screenDiskConfirmDeleteName:
		return a.viewDiskConfirmDeleteName()
	case screenDiskResize:
		return a.diskResize.View()
	case screenDiskAttach:
		return a.diskAttach.View()
	case screenDiskAttachConfirm:
		return titleStyle.Render("Attach Disk to VM") + "\n\n" + a.confirmForm.View() + "\n" + dimStyle.Render("esc/ctrl+c cancel")
	case screenDiskMountOptions:
		return a.diskMountOpts.View()
	case screenDiskDetach:
		return a.viewDiskDetach()
	case screenDiskDetachFromVM:
		return a.diskDetachVM.View()
	case screenSettings:
		return a.settings.View()
	case screenUpdateInfo:
		return renderUpdateInfo(a.width)
	case screenMain:
		a.vmlist.hideHelpBar = a.cmdPalette.active
		a.disklist.hideHelpBar = a.cmdPalette.active
		var b strings.Builder
		b.WriteString(renderTitle(a.gradientOffset))
		b.WriteString("\n\n")
		var lastRefreshed time.Time
		switch a.activeTab {
		case tabInstances:
			lastRefreshed = a.vmlist.lastRefreshed
		case tabDataDisks:
			lastRefreshed = a.disklist.lastRefreshed
		}
		b.WriteString(renderTabBar(a.activeTab, a.width, lastRefreshed))
		b.WriteString("\n\n")
		switch a.activeTab {
		case tabInstances:
			b.WriteString(a.vmlist.ViewContent())
		case tabDataDisks:
			b.WriteString(a.disklist.ViewContent())
		}
		if a.bgRunning {
			b.WriteString("\n" + infoStyle.Render(fmt.Sprintf("⟳ %s (p to view)", a.bgTitle)))
		}
		if a.cmdPalette.active {
			b.WriteString("\n")
			b.WriteString(a.cmdPalette.View())
		}
		return b.String()
	}
	return ""
}

func (a *App) applyFilterArgs(args string) {
	args = strings.TrimSpace(args)
	if args != "" {
		// Has args — apply filter directly
		var prop, value string
		if strings.HasPrefix(args, "\"") && strings.HasSuffix(args, "\"") {
			value = strings.Trim(args, "\"")
		} else {
			parts := strings.SplitN(args, " ", 2)
			if len(parts) == 2 {
				prop = strings.ToLower(parts[0])
				value = parts[1]
			} else {
				value = parts[0]
			}
		}
		switch a.activeTab {
		case tabInstances:
			a.vmlist.filterProp = prop
			a.vmlist.filterValue = value
			a.vmlist.recomputeFilter()
			a.vmlist.cursor = 0
			a.vmlist.scrollTop = 0
			a.vmlist.adjustScroll()
		case tabDataDisks:
			a.disklist.filterProp = prop
			a.disklist.filterValue = value
			a.disklist.recomputeFilter()
			a.disklist.cursor = 0
			a.disklist.scrollTop = 0
			a.disklist.adjustScroll()
		}
	} else {
		// No args — open filter input, suspend filter to show full list
		switch a.activeTab {
		case tabInstances:
			a.vmlist.filterActive = true
			a.vmlist.filterInput = ""
			a.vmlist.filteredIndices = nil
			a.vmlist.cursor = 0
			a.vmlist.scrollTop = 0
			a.vmlist.adjustScroll()
		case tabDataDisks:
			a.disklist.filterActive = true
			a.disklist.filterInput = ""
			a.disklist.filteredIndices = nil
			a.disklist.cursor = 0
			a.disklist.scrollTop = 0
			a.disklist.adjustScroll()
		}
	}
}

// --- Dispatch Action ---

func (a App) dispatchAction(action menuAction) (tea.Model, tea.Cmd) {
	switch action {
	case actionStartTunnels:
		a.bgRunning = true
		a.bgSourceTab = tabInstances
		a.bgTitle = "Starting instance and tunnels..."
		a.progress = newProgressModel("Starting instance and tunnels...")
		a.screen = screenProgress
		a.retry = a.cmdStartTunnels()
		return a, tea.Batch(a.progress.Init(), a.retry)

	case actionStopTunnels:
		a.confirmValue = new(bool)
		a.confirmForm = huh.NewForm(
			huh.NewGroup(
				huh.NewConfirm().
					Title("Also stop the VM to save costs?").
					Value(a.confirmValue),
			),
		)
		a.screen = screenConfirmStopVM
		return a, a.confirmForm.Init()

	case actionSSH:
		c, err := core.SSHCommand(a.activeConfig.VMName)
		if err != nil {
			a.vmlist.flashMsg = err.Error()
			a.vmlist.flashIsError = true
			return a, nil
		}
		return a, tea.ExecProcess(c, func(err error) tea.Msg {
			return backToMenuMsg{}
		})

	case actionSSHWindow:
		c, err := core.SSHCommand(a.activeConfig.VMName)
		if err != nil {
			return a, func() tea.Msg { return terminalOpenedMsg{err: err} }
		}
		return a, func() tea.Msg {
			t, err := core.OpenTerminal(context.Background(), "", c)
			return terminalOpenedMsg{t.Name, err}
		}

	case actionTransfer:
		a.transferForm = newTransferModel(a.activeConfig)
		a.screen = screenTransfer
		return a, a.transferForm.Init()

	case actionTransferTunnel:
		cfg := a.activeConfig
		// Reuse the VM's existing transfer tunnel rather than opening a second one.
		if t, ok := a.core.ReuseTransferTunnel(cfg.VMName); ok {
			a.transferTunnel = newTransferTunnelModel(t)
			a.screen = screenTransferTunnel
			return a, nil
		}
		a.bgRunning = true
		a.bgSourceTab = tabInstances
		a.bgTitle = "Opening transfer tunnel..."
		a.progress = newProgressModel("Opening transfer tunnel...")
		a.screen = screenProgress
		a.retry = a.cmdStartTransferTunnel(cfg)
		return a, tea.Batch(a.progress.Init(), a.retry)

	case actionStopAll:
		a.confirmValue = new(bool)
		a.confirmForm = huh.NewForm(
			huh.NewGroup(
				huh.NewConfirm().
					Title("Stop all tunnels and instances?").
					Description("This will stop tunnels and VMs across all projects.").
					Value(a.confirmValue),
			),
		)
		a.screen = screenConfirmStopAll
		return a, a.confirmForm.Init()

	case actionDestroy:
		a.confirmValue = new(bool)
		a.confirmForm = huh.NewForm(
			huh.NewGroup(
				huh.NewConfirm().
					Title(fmt.Sprintf("Destroy VM '%s' and all resources?", a.activeConfig.VMName)).
					Description("This cannot be undone.").
					Value(a.confirmValue),
			),
		)
		a.screen = screenConfirmDestroy
		return a, a.confirmForm.Init()
	}
	return a, nil
}

// --- Config ---

func (a App) updateConfig(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	a.config, cmd = a.config.Update(msg)

	switch msg.(type) {
	case configDoneMsg:
		// Review/confirm before running terraform apply, so a stray Enter on the
		// last field can't launch (or update) a VM without an explicit yes.
		a.activeConfig = msg.(configDoneMsg).cfg
		a.vmPlan, a.vmPlanErr = nil, nil
		a.screen = screenConfirmCreate
		return a, a.cmdPlanVM(a.activeConfig)

	case configCancelMsg:
		a.editMode = false
		a, cmd = a.refreshVMList()
		return a, cmd
	}

	return a, cmd
}

// --- Settings ---

func (a App) updateSettings(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	a.settings, cmd = a.settings.Update(msg)

	switch msg.(type) {
	case settingsDoneMsg:
		// Refresh both lists since data directory may have changed
		a.screen = screenMain
		a.vmlist.loading = true
		a.vmlist.refreshStart = time.Now()
		a.disklist.loading = true
		a.disklist.refreshStart = time.Now()
		return a, tea.Batch(a.vmlist.load, a.vmlist.spinner.Tick, a.disklist.load, a.disklist.spinner.Tick)
	case settingsCancelMsg:
		// Refresh lists in case files were moved externally
		a.screen = screenMain
		a.vmlist.loading = true
		a.vmlist.refreshStart = time.Now()
		a.disklist.loading = true
		a.disklist.refreshStart = time.Now()
		return a, tea.Batch(a.vmlist.load, a.vmlist.spinner.Tick, a.disklist.load, a.disklist.spinner.Tick)
	}

	return a, cmd
}

// --- Progress ---

func (a App) updateProgress(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	a.progress, cmd = a.progress.Update(msg)

	switch msg.(type) {
	case tea.KeyMsg:
		key := msg.(tea.KeyMsg).String()

		if key == "ctrl+c" {
			if a.progress.done {
				if a.progress.title == "Destroying VM..." && a.progress.err == nil {
					a.activeConfig = config.Config{}
				}
				return a.refreshSourceTab()
			}
			a.screen = screenMain
			return a, a.progress.spinner.Tick
		}

		// Allow esc to return to main screen while operation runs in background
		if key == "esc" && !a.progress.done {
			a.screen = screenMain
			return a, a.progress.spinner.Tick
		}

		if key == "enter" && a.progress.done {
			if a.progress.err != nil {
				return a.refreshSourceTab()
			}
			// Disk operations return to their source tab's list
			if a.bgSourceTab == tabDataDisks {
				return a.refreshDiskList()
			}
			if strings.Contains(a.bgTitle, "Attaching") ||
				strings.Contains(a.bgTitle, "Detaching") {
				return a.refreshSourceTab()
			}
			if a.progress.title == "Destroying VM..." {
				a.activeConfig = config.Config{}
				a, cmd = a.refreshVMList()
				return a, cmd
			}
			if a.progress.title == "Stopping all tunnels and instances..." ||
				a.progress.title == "Stopping tunnels and VM..." {
				a, cmd = a.refreshVMList()
				return a, cmd
			}
			// After successful launch or tunnel start, show status
			a.status = newStatusModel(a.activeConfig, a.core.VMTunnels(a.activeConfig.VMName), a.findVMAttachedDisks(a.activeConfig.VMName), "")
			a.screen = screenStatus
			return a, nil
		}
	}

	return a, cmd
}

// refreshSourceTab returns to the tab that started the background operation.
func (a App) refreshSourceTab() (App, tea.Cmd) {
	if a.bgSourceTab == tabDataDisks {
		return a.refreshDiskList()
	}
	return a.refreshVMList()
}

// --- Status ---

func (a App) updateStatus(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	a.status, cmd = a.status.Update(msg)

	switch msg.(type) {
	case backToMenuMsg:
		a, cmd = a.refreshVMList()
		return a, cmd
	}

	return a, cmd
}

// --- Confirm Destroy ---

func (a App) updateConfirmDestroy(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		if msg.String() == "esc" || msg.String() == "ctrl+c" {
			a.screen = screenMain
			return a, nil
		}
	}

	form, cmd := a.confirmForm.Update(msg)
	if f, ok := form.(*huh.Form); ok {
		a.confirmForm = f
	}

	if a.confirmForm.State == huh.StateCompleted {
		if *a.confirmValue {
			// Transition to name confirmation screen
			a.confirmNameValue = new(string)
			vmName := a.activeConfig.VMName
			a.confirmForm = huh.NewForm(
				huh.NewGroup(
					huh.NewInput().
						Title(fmt.Sprintf("Type '%s' to confirm destruction", vmName)).
						Description("This cannot be undone.").
						Value(a.confirmNameValue).
						Validate(func(s string) error {
							if s != vmName {
								return fmt.Errorf("name does not match")
							}
							return nil
						}),
				),
			)
			a.screen = screenConfirmDestroyName
			return a, a.confirmForm.Init()
		}
		a.screen = screenMain
		return a, nil
	}

	return a, cmd
}

func (a App) viewConfirmDestroy() string {
	return titleStyle.Render("Destroy VM") + "\n\n" + a.confirmForm.View() + "\n" + dimStyle.Render("esc/ctrl+c cancel")
}

// --- Confirm Destroy Name ---

func (a App) updateConfirmDestroyName(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		if msg.String() == "esc" || msg.String() == "ctrl+c" {
			a.screen = screenMain
			return a, nil
		}
	}

	form, cmd := a.confirmForm.Update(msg)
	if f, ok := form.(*huh.Form); ok {
		a.confirmForm = f
	}

	if a.confirmForm.State == huh.StateCompleted {
		a.bgRunning = true
		a.bgSourceTab = tabInstances
		a.bgTitle = "Destroying VM..."
		a.progress = newProgressModel("Destroying VM...")
		a.screen = screenProgress
		a.retry = a.cmdDestroyVM()
		return a, tea.Batch(a.progress.Init(), a.retry)
	}

	return a, cmd
}

func (a App) viewConfirmDestroyName() string {
	return titleStyle.Render("Confirm Destroy") + "\n\n" + a.confirmForm.View() + "\n" + dimStyle.Render("esc/ctrl+c cancel")
}

// --- Confirm Stop VM ---

func (a App) updateConfirmStopVM(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		if msg.String() == "esc" || msg.String() == "ctrl+c" {
			a.screen = screenMain
			return a, nil
		}
	}

	form, cmd := a.confirmForm.Update(msg)
	if f, ok := form.(*huh.Form); ok {
		a.confirmForm = f
	}

	if a.confirmForm.State == huh.StateCompleted {
		if *a.confirmValue {
			a.bgRunning = true
			a.bgSourceTab = tabInstances
			a.bgTitle = "Stopping tunnels and VM..."
			a.progress = newProgressModel("Stopping tunnels and VM...")
			a.screen = screenProgress
			a.retry = a.cmdStopVM()
			return a, tea.Batch(a.progress.Init(), a.retry)
		}

		msg := "Tunnels stopped."
		if err := a.core.StopTunnels(context.Background(), a.activeConfig.VMName); err != nil {
			msg = fmt.Sprintf("Tunnels not stopped: %v", err)
		}
		a.status = newStatusModel(a.activeConfig, nil, a.findVMAttachedDisks(a.activeConfig.VMName), msg)
		a.screen = screenStatus
		return a, nil
	}

	return a, cmd
}

func (a App) viewConfirmStopVM() string {
	return titleStyle.Render("Stop Tunnels") + "\n\n" + a.confirmForm.View() + "\n" + dimStyle.Render("esc/ctrl+c cancel")
}

// --- Confirm Stop All ---

func (a App) updateConfirmStopAll(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		if msg.String() == "esc" || msg.String() == "ctrl+c" {
			a.screen = screenMain
			return a, nil
		}
	}

	form, cmd := a.confirmForm.Update(msg)
	if f, ok := form.(*huh.Form); ok {
		a.confirmForm = f
	}

	if a.confirmForm.State == huh.StateCompleted {
		if *a.confirmValue {
			a.bgRunning = true
			a.bgSourceTab = tabInstances
			a.bgTitle = "Stopping all tunnels and instances..."
			a.progress = newProgressModel("Stopping all tunnels and instances...")
			a.screen = screenProgress
			a.retry = a.cmdStopAll()
			return a, tea.Batch(a.progress.Init(), a.retry)
		}
		a.screen = screenMain
		return a, nil
	}

	return a, cmd
}

func (a App) viewConfirmStopAll() string {
	return titleStyle.Render("Stop All") + "\n\n" + a.confirmForm.View() + "\n" + dimStyle.Render("esc/ctrl+c cancel")
}

// --- Confirm Create / Update ---

func (a App) updateConfirmCreate(msg tea.Msg) (tea.Model, tea.Cmd) {
	if msg, ok := msg.(tea.KeyMsg); ok {
		if msg.String() == "esc" || msg.String() == "ctrl+c" {
			// Back to the config form so nothing entered is lost.
			a.screen = screenConfig
			return a, a.config.reopen()
		}
	}
	if msg, ok := msg.(vmPlanMsg); ok {
		if msg.cfg != a.activeConfig || a.vmPlan != nil {
			return a, nil // for an earlier version of the form
		}
		if a.vmPlanErr = msg.err; msg.err != nil {
			return a, nil
		}
		a.vmPlan = &msg.plan
		confirm := huh.NewConfirm().Title("Create this VM?")
		switch {
		case msg.plan.Replaces():
			confirm.Title(fmt.Sprintf("Destroy and recreate VM '%s'?", msg.cfg.VMName)).
				Affirmative("Destroy and recreate").Negative("No")
		case !msg.plan.Create:
			confirm.Title("Apply these changes and update the VM?")
		}
		a.confirmValue = new(bool)
		a.confirmForm = huh.NewForm(huh.NewGroup(confirm.Value(a.confirmValue)))
		return a, a.confirmForm.Init()
	}
	if a.vmPlan == nil {
		return a, nil
	}

	form, cmd := a.confirmForm.Update(msg)
	if f, ok := form.(*huh.Form); ok {
		a.confirmForm = f
	}

	if a.confirmForm.State == huh.StateCompleted {
		if !*a.confirmValue {
			// Declined: return to the editable form rather than discarding it.
			a.screen = screenConfig
			return a, a.config.reopen()
		}

		cfg := a.activeConfig
		a.bgRunning = true
		a.bgSourceTab = tabInstances

		title := "Launching VM..."
		if !a.vmPlan.Create {
			title = "Updating VM..."
		}
		a.editMode = false

		a.bgTitle = title
		a.progress = newProgressModel(title)
		a.screen = screenProgress
		a.retry = a.cmdLaunchVM(cfg, *a.vmPlan)
		return a, tea.Batch(a.progress.Init(), a.retry)
	}

	return a, cmd
}

func (a App) viewConfirmCreate() string {
	title := "Review New VM"
	if a.editMode {
		title = "Review VM Changes"
	}
	c := a.activeConfig
	summary := fmt.Sprintf(
		"VM Name:       %s\nImage:         %s\nImage Project: %s\nRegion:        %s\nZone:          %s\nMachine Type:  %s\nBoot Disk:     %s GB\nPort Mapping:  %s",
		c.VMName, c.Image, c.ImageProject, c.Region, c.Zone, c.MachineType, c.BootDiskSize, c.PortMapping,
	)
	back := dimStyle.Render("esc/ctrl+c back to edit")
	top := titleStyle.Render(title) + "\n\n" + summary + "\n\n"
	switch {
	case a.vmPlanErr != nil:
		return top + errorStyle.Render("Error: "+a.vmPlanErr.Error()) + "\n\n" + back
	case a.vmPlan == nil:
		return top + dimStyle.Render("Checking what this would change...") + "\n\n" + back
	}
	return top + describeVMPlan(*a.vmPlan) + a.confirmForm.View() + "\n" + back
}

// describeVMPlan lists what an update changes, and warns if it may replace the VM.
func describeVMPlan(plan core.VMPlan) string {
	if plan.Create {
		return ""
	}
	var b strings.Builder
	if len(plan.Changes) == 0 {
		b.WriteString("No settings change. Updating repairs what is missing.\n")
	} else {
		b.WriteString("Changes:\n")
	}
	for _, ch := range plan.Changes {
		line := fmt.Sprintf("  %s: %s → %s", ch.Field, cmp.Or(ch.From, "none"), cmp.Or(ch.To, "none"))
		if ch.Replaces {
			line = errorStyle.Render(line + "  (recreates the VM)")
		}
		b.WriteString(line + "\n")
	}
	if plan.Replaces() {
		b.WriteString("\n" + errorStyle.Render("This may DESTROY the VM and create it anew. Everything on its boot disk would be lost.") +
			"\nCopy what you need off it first. Data disks are kept.\n")
	}
	return b.String() + "\n"
}

// refreshVMList switches to the VM list screen and triggers a background
// reload while keeping the existing VM data and layout dimensions visible.
func (a App) refreshVMList() (App, tea.Cmd) {
	a.screen = screenMain
	a.activeTab = tabInstances
	a.vmlist.loading = true
	a.vmlist.refreshStart = time.Now()
	return a, tea.Batch(a.vmlist.load, a.vmlist.spinner.Tick)
}

// --- VM List ---

func (a App) updateVMList(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	a.vmlist, cmd = a.vmlist.Update(msg)

	switch msg := msg.(type) {
	case backToMenuMsg:
		a, cmd = a.refreshVMList()
		return a, cmd

	case vmListActionMsg:
		if a.bgRunning {
			a.vmlist.flashMsg = fmt.Sprintf("Please wait — %s (p to view progress)", a.bgTitle)
			a.vmlist.flashIsError = true
			return a, nil
		}
		if msg.action == actionLaunch {
			a.config = newConfigModel(a.core)
			a.screen = screenConfig
			return a, a.config.Init()
		}
		if msg.action == actionInfo {
			a.activeConfig = msg.cfg
			a.status = newStatusModel(msg.cfg, a.core.VMTunnels(msg.cfg.VMName), a.findVMAttachedDisks(msg.cfg.VMName), "")
			a.screen = screenStatus
			return a, nil
		}
		if msg.action == actionStopAll {
			return a.dispatchAction(actionStopAll)
		}
		if msg.action == actionAttachDiskToVM {
			a.activeConfig = msg.cfg
			a.vmlist.loading = true
			a.vmlist.refreshStart = time.Now()
			a.vmlist.loadingText = "Loading available disks..."
			return a, tea.Batch(a.vmlist.spinner.Tick, loadDisksForVM(msg.cfg))
		}
		if msg.action == actionEdit {
			a.editMode = true
			a.activeConfig = msg.cfg
			a.config = newEditConfigModel(a.core, msg.cfg)
			a.screen = screenConfig
			return a, a.config.Init()
		}
		a.activeConfig = msg.cfg
		return a.dispatchAction(msg.action)
	case vmAttachDisksReadyMsg:
		a.vmlist.loading = false
		a.vmlist.loadingText = ""
		if len(msg.diskNames) == 0 {
			a.vmlist.flashMsg = fmt.Sprintf("No managed disks found in project %s, zone %s", msg.vmCfg.ProjectID, msg.vmCfg.Zone)
			a.vmlist.flashIsError = true
			return a, nil
		}
		a.diskAttach = newDiskAttachFromVMModel(msg.vmCfg, msg.diskNames, msg.diskCfgs)
		a.screen = screenDiskAttach
		return a, a.diskAttach.Init()

	case vmDetachDiskMsg:
		a.diskDetachVM = newDiskDetachFromVMModel(msg.vmCfg, msg.diskCfgs)
		a.screen = screenDiskDetachFromVM
		return a, a.diskDetachVM.Init()

	case tea.KeyMsg:
		_ = msg // handled by vmlist model
	}

	return a, cmd
}

// --- Disk List ---

func (a App) updateDiskList(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	a.disklist, cmd = a.disklist.Update(msg)

	switch msg := msg.(type) {
	case diskListActionMsg:
		if a.bgRunning {
			a.disklist.flashMsg = fmt.Sprintf("Please wait — %s (p to view progress)", a.bgTitle)
			a.disklist.flashIsError = true
			return a, nil
		}
		a.activeDisk = msg.disk
		return a.dispatchDiskAction(msg.action, msg.disk)

	case diskAttachReadyMsg:
		a.disklist.loading = false
		a.disklist.loadingText = ""
		a.diskAttach = newDiskAttachModel(msg.disk.cfg, msg.vmNames, msg.vmUsernames, msg.vmProjectIDs, msg.formatted)
		a.screen = screenDiskAttach
		return a, a.diskAttach.Init()
	}

	return a, cmd
}

func (a App) dispatchDiskAction(action diskAction, disk diskEntry) (tea.Model, tea.Cmd) {
	switch action {
	case actionDiskCreate:
		a.diskForm = newDiskCreateModel(a.core.GCloud.Project(context.Background()))
		a.screen = screenDiskCreate
		return a, a.diskForm.Init()

	case actionDiskImport:
		a.diskImport = newDiskImportModel(a.core.GCloud.Project(context.Background()))
		a.screen = screenDiskImport
		return a, a.diskImport.Init()

	case actionDiskDelete:
		a.confirmValue = new(bool)
		a.confirmForm = huh.NewForm(
			huh.NewGroup(
				huh.NewConfirm().
					Title(fmt.Sprintf("Delete disk '%s'?", disk.cfg.Name)).
					Description("This permanently destroys the data and cannot be undone.").
					Value(a.confirmValue),
			),
		)
		a.screen = screenDiskConfirmDelete
		return a, a.confirmForm.Init()

	case actionDiskResize:
		currentSize := disk.status.SizeGB
		if currentSize == "" {
			currentSize = disk.cfg.SizeGB
		}
		a.diskResize = newDiskResizeModel(disk.cfg, currentSize)
		a.screen = screenDiskResize
		return a, a.diskResize.Init()

	case actionDiskAttach:
		// Show spinner while checking running VMs
		a.disklist.loading = true
		a.disklist.refreshStart = time.Now()
		a.disklist.loadingText = "Checking running instances..."
		a.activeDisk = disk
		return a, tea.Batch(a.disklist.spinner.Tick, a.loadRunningVMs(disk))

	case actionDiskDetach:
		if len(disk.status.Users) == 0 {
			return a, nil
		}
		a.detachInstance = new(string)
		a.confirmValue = new(bool)
		if len(disk.status.Users) == 1 {
			// Single user — simple confirm
			*a.detachInstance = disk.status.Users[0]
			a.confirmForm = huh.NewForm(
				huh.NewGroup(
					huh.NewConfirm().
						Title(fmt.Sprintf("Detach disk '%s' from '%s'?", disk.cfg.Name, disk.status.Users[0])).
						Value(a.confirmValue),
				),
			)
		} else {
			// Multiple users — select which instance or all
			var opts []huh.Option[string]
			opts = append(opts, huh.NewOption(fmt.Sprintf("All (%d instances)", len(disk.status.Users)), "__all__"))
			for _, u := range disk.status.Users {
				opts = append(opts, huh.NewOption(u, u))
			}
			a.confirmForm = huh.NewForm(
				huh.NewGroup(
					huh.NewSelect[string]().
						Title(fmt.Sprintf("Detach disk '%s' from which instance?", disk.cfg.Name)).
						Options(opts...).
						Value(a.detachInstance),
				),
				huh.NewGroup(
					huh.NewConfirm().
						Title("Confirm detach?").
						Value(a.confirmValue),
				),
			)
		}
		a.screen = screenDiskDetach
		return a, a.confirmForm.Init()
	}
	return a, nil
}

// findVMAttachedDisks returns the attached disk names for a VM from the already-loaded vmlist.
func (a App) findVMAttachedDisks(vmName string) []string {
	for _, vm := range a.vmlist.vms {
		if vm.cfg.VMName == vmName {
			return vm.attachedDisks
		}
	}
	return nil
}

// loadDisksForVM returns a tea.Cmd that finds managed disks in the same project/zone as the VM.
func loadDisksForVM(vmCfg config.Config) tea.Cmd {
	return func() tea.Msg {
		disks, _ := core.DisksForVM(vmCfg.VMName)
		var names []string
		cfgs := make(map[string]config.DiskConfig)
		for _, d := range disks {
			names = append(names, d.Name)
			cfgs[d.Name] = d
		}
		return vmAttachDisksReadyMsg{vmCfg: vmCfg, diskNames: names, diskCfgs: cfgs}
	}
}

// loadRunningVMs returns a tea.Cmd that checks for running VMs in the background.
func (a *App) loadRunningVMs(disk diskEntry) tea.Cmd {
	return func() tea.Msg {
		msg := diskAttachReadyMsg{
			disk:         disk,
			vmUsernames:  make(map[string]string),
			vmProjectIDs: make(map[string]string),
			formatted:    disk.cfg.Formatted == "true",
		}
		vms, _ := a.core.VMsForDisk(context.Background(), disk.cfg.Name)
		for _, vm := range vms {
			name := vm.Config.VMName
			msg.vmNames = append(msg.vmNames, name)
			msg.vmUsernames[name] = vm.Config.Username
			msg.vmProjectIDs[name] = vm.Config.ProjectID
		}
		return msg
	}
}

// refreshDiskList switches to the disk list tab and triggers a reload.
func (a App) refreshDiskList() (App, tea.Cmd) {
	a.screen = screenMain
	a.activeTab = tabDataDisks
	a.disklist.loading = true
	a.disklist.refreshStart = time.Now()
	a.vmlist.loading = true
	a.vmlist.refreshStart = time.Now()
	return a, tea.Batch(a.disklist.load, a.disklist.spinner.Tick, a.vmlist.load, a.vmlist.spinner.Tick)
}

// --- File Transfer Screens ---

func (a App) updateTransfer(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	a.transferForm, cmd = a.transferForm.Update(msg)

	switch msg := msg.(type) {
	case transferFormDoneMsg:
		a.activeConfig = msg.cfg
		a.bgRunning = true
		a.bgSourceTab = tabInstances
		a.bgTitle = "Copying files..."
		a.progress = newProgressModel("Copying files...")
		a.screen = screenProgress
		a.retry = a.cmdTransfer(msg.cfg, msg.spec)
		return a, tea.Batch(a.progress.Init(), a.retry)

	case transferFormCancelMsg:
		a, cmd = a.refreshVMList()
		return a, cmd
	}

	return a, cmd
}

func (a App) updateTransferTunnel(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	a.transferTunnel, cmd = a.transferTunnel.Update(msg)

	switch msg := msg.(type) {
	case transferTunnelCloseMsg:
		a.core.CloseTransferTunnels()
		a, cmd = a.refreshVMList()
		a.vmlist.flashMsg = fmt.Sprintf("Transfer tunnel for %s closed", msg.vm)
		a.vmlist.flashIsError = false
		return a, cmd

	case backToMenuMsg:
		a, cmd = a.refreshVMList()
		return a, cmd
	}

	return a, cmd
}

// cmdTransfer runs a single scp transfer, streaming gcloud/scp output into the
// progress log.
func (a *App) cmdTransfer(cfg config.Config, spec core.TransferSpec) tea.Cmd {
	return func() tea.Msg {
		return opDone(a.core.Transfer(context.Background(), cfg.VMName, spec))
	}
}

// cmdStartTransferTunnel opens a raw IAP tunnel to the VM's SSH port and hands
// off to the panel that shows the generated scp/rsync/sftp commands.
func (a *App) cmdStartTransferTunnel(cfg config.Config) tea.Cmd {
	return func() tea.Msg {
		t, err := a.core.OpenTransferTunnel(context.Background(), cfg.VMName)
		if err != nil {
			return opDone(err)
		}
		return transferTunnelReadyMsg{tunnel: t}
	}
}

type transferTunnelReadyMsg struct {
	tunnel core.TransferTunnel
}

// --- Disk Create Screen ---

func (a App) updateDiskCreate(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	a.diskForm, cmd = a.diskForm.Update(msg)

	switch msg.(type) {
	case diskFormDoneMsg:
		cfg := msg.(diskFormDoneMsg).cfg
		a.bgRunning = true
		a.bgSourceTab = tabDataDisks
		a.bgTitle = "Creating data disk..."
		a.progress = newProgressModel("Creating data disk...")
		a.screen = screenProgress
		a.retry = a.cmdCreateDisk(cfg)
		return a, tea.Batch(a.progress.Init(), a.retry)

	case diskFormCancelMsg:
		a, cmd = a.refreshDiskList()
		return a, cmd
	}

	return a, cmd
}

// --- Disk Import Screen ---

func (a App) updateDiskImportScreen(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	a.diskImport, cmd = a.diskImport.Update(msg)

	switch msg.(type) {
	case diskImportDoneMsg:
		cfg := msg.(diskImportDoneMsg).cfg
		a.bgRunning = true
		a.bgSourceTab = tabDataDisks
		a.bgTitle = "Importing disk..."
		a.progress = newProgressModel("Importing disk...")
		a.screen = screenProgress
		a.retry = a.cmdImportDisk(cfg)
		return a, tea.Batch(a.progress.Init(), a.retry)

	case diskImportCancelMsg:
		a, cmd = a.refreshDiskList()
		return a, cmd
	}

	return a, cmd
}

// --- Disk Confirm Delete ---

func (a App) updateDiskConfirmDelete(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		if msg.String() == "esc" || msg.String() == "ctrl+c" {
			a.screen = screenMain
			return a, nil
		}
	}

	form, cmd := a.confirmForm.Update(msg)
	if f, ok := form.(*huh.Form); ok {
		a.confirmForm = f
	}

	if a.confirmForm.State == huh.StateCompleted {
		if *a.confirmValue {
			a.confirmNameValue = new(string)
			diskName := a.activeDisk.cfg.Name
			a.confirmForm = huh.NewForm(
				huh.NewGroup(
					huh.NewInput().
						Title(fmt.Sprintf("Type '%s' to confirm deletion", diskName)).
						Description("This cannot be undone.").
						Value(a.confirmNameValue).
						Validate(func(s string) error {
							if s != diskName {
								return fmt.Errorf("name does not match")
							}
							return nil
						}),
				),
			)
			a.screen = screenDiskConfirmDeleteName
			return a, a.confirmForm.Init()
		}
		a.screen = screenMain
		return a, nil
	}

	return a, cmd
}

func (a App) viewDiskConfirmDelete() string {
	return titleStyle.Render("Delete Data Disk") + "\n\n" + a.confirmForm.View() + "\n" + dimStyle.Render("esc/ctrl+c cancel")
}

// --- Disk Confirm Delete Name ---

func (a App) updateDiskConfirmDeleteName(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		if msg.String() == "esc" || msg.String() == "ctrl+c" {
			a.screen = screenMain
			return a, nil
		}
	}

	form, cmd := a.confirmForm.Update(msg)
	if f, ok := form.(*huh.Form); ok {
		a.confirmForm = f
	}

	if a.confirmForm.State == huh.StateCompleted {
		a.bgRunning = true
		a.bgSourceTab = tabDataDisks
		a.bgTitle = "Deleting data disk..."
		a.progress = newProgressModel("Deleting data disk...")
		a.screen = screenProgress
		a.retry = a.cmdDeleteDisk(a.activeDisk.cfg.Name)
		return a, tea.Batch(a.progress.Init(), a.retry)
	}

	return a, cmd
}

func (a App) viewDiskConfirmDeleteName() string {
	return titleStyle.Render("Confirm Delete Disk") + "\n\n" + a.confirmForm.View() + "\n" + dimStyle.Render("esc/ctrl+c cancel")
}

// --- Disk Resize Screen ---

func (a App) updateDiskResizeScreen(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	a.diskResize, cmd = a.diskResize.Update(msg)

	switch msg.(type) {
	case diskResizeDoneMsg:
		cfg := msg.(diskResizeDoneMsg).cfg
		a.bgRunning = true
		a.bgSourceTab = tabDataDisks
		a.bgTitle = "Resizing data disk..."
		a.progress = newProgressModel("Resizing data disk...")
		a.screen = screenProgress
		a.retry = a.cmdResizeDisk(cfg)
		return a, tea.Batch(a.progress.Init(), a.retry)

	case diskResizeCancelMsg:
		a, cmd = a.refreshDiskList()
		return a, cmd
	}

	return a, cmd
}

// --- Disk Attach Screen ---

func (a App) updateDiskAttachScreen(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	a.diskAttach, cmd = a.diskAttach.Update(msg)

	switch msg.(type) {
	case diskAttachDoneMsg:
		done := msg.(diskAttachDoneMsg)
		a.lastAttachOpts = done
		a.diskAttach.lastAttachDone = done

		if !done.mount {
			// Confirm attach without mount
			a.confirmValue = new(bool)
			a.confirmForm = huh.NewForm(
				huh.NewGroup(
					huh.NewConfirm().
						Title(fmt.Sprintf("Attach '%s' to '%s' without mounting?", done.diskCfg.Name, done.instanceName)).
						Description("The disk will be attached but not mounted. You can mount it later.").
						Value(a.confirmValue),
				),
			)
			a.screen = screenDiskAttachConfirm
			return a, a.confirmForm.Init()
		}

		// Mount requested
		if done.sourceTab == tabDataDisks {
			// Disk-tab form already collected mount options — go straight to attach
			a.bgRunning = true
			a.bgSourceTab = done.sourceTab
			a.bgTitle = "Attaching and mounting disk..."
			a.progress = newProgressModel("Attaching and mounting disk...")
			a.screen = screenProgress
			a.retry = a.cmdAttachDisk(done)
			return a, tea.Batch(a.progress.Init(), a.retry)
		}
		// VM-tab flow — show separate mount options form with correct disk name
		a.diskAttach.fields.mountPoint = fmt.Sprintf("/mnt/disks/%s", done.diskCfg.Name)
		formatted := done.diskCfg.Formatted == "true"
		a.diskMountOpts = newDiskMountOptionsModel(a.diskAttach.fields, formatted)
		a.screen = screenDiskMountOptions
		return a, a.diskMountOpts.Init()

	case diskAttachCancelMsg:
		a, cmd = a.refreshDiskList()
		return a, cmd
	}

	return a, cmd
}

// --- Disk Attach Confirm (no-mount) ---

func (a App) updateDiskAttachConfirm(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		if msg.String() == "esc" || msg.String() == "ctrl+c" {
			// Back to Form 1
			a.diskAttach.rebuildForm()
			a.screen = screenDiskAttach
			return a, a.diskAttach.Init()
		}
	}

	form, cmd := a.confirmForm.Update(msg)
	if f, ok := form.(*huh.Form); ok {
		a.confirmForm = f
	}

	if a.confirmForm.State == huh.StateCompleted {
		if *a.confirmValue {
			done := a.lastAttachOpts
			a.bgRunning = true
			a.bgSourceTab = done.sourceTab
			a.bgTitle = "Attaching disk..."
			a.progress = newProgressModel("Attaching disk...")
			a.screen = screenProgress
			a.retry = a.cmdAttachDisk(done)
			return a, tea.Batch(a.progress.Init(), a.retry)
		}
		// User declined — back to Form 1
		a.diskAttach.rebuildForm()
		a.screen = screenDiskAttach
		return a, a.diskAttach.Init()
	}

	return a, cmd
}

// --- Disk Mount Options Screen ---

func (a App) updateDiskMountOptionsScreen(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	a.diskMountOpts, cmd = a.diskMountOpts.Update(msg)

	switch msg.(type) {
	case diskMountOptionsDoneMsg:
		// Build the full done message from the accumulated fields
		f := a.lastAttachOpts
		fields := a.diskAttach.fields
		f.mount = true
		f.mountPoint = fields.mountPoint
		f.formatDisk = fields.formatDisk
		f.fsType = fields.fsType
		f.owner = fields.owner
		a.lastAttachOpts = f

		a.bgRunning = true
		a.bgSourceTab = f.sourceTab
		a.bgTitle = "Attaching and mounting disk..."
		a.progress = newProgressModel("Attaching and mounting disk...")
		a.screen = screenProgress
		a.retry = a.cmdAttachDisk(f)
		return a, tea.Batch(a.progress.Init(), a.retry)

	case diskMountOptionsBackMsg:
		// Go back to Form 1 (attach form) with previous selections preserved
		a.diskAttach.rebuildForm()
		a.screen = screenDiskAttach
		return a, a.diskAttach.Init()

	case diskMountOptionsCancelMsg:
		// Full cancel — back to disk list
		a, cmd = a.refreshDiskList()
		return a, cmd
	}

	return a, cmd
}

// --- Disk Detach from VM Screen ---

func (a App) updateDiskDetachFromVMScreen(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	a.diskDetachVM, cmd = a.diskDetachVM.Update(msg)

	switch msg.(type) {
	case diskDetachFromVMDoneMsg:
		done := msg.(diskDetachFromVMDoneMsg)
		a.bgRunning = true
		a.bgSourceTab = tabInstances
		diskCount := len(done.diskCfgs)
		if diskCount == 1 {
			a.bgTitle = fmt.Sprintf("Detaching disk '%s'...", done.diskCfgs[0].Name)
		} else {
			a.bgTitle = fmt.Sprintf("Detaching %d disks...", diskCount)
		}
		a.progress = newProgressModel(a.bgTitle)
		a.screen = screenProgress
		a.retry = a.cmdDetachDisksFromVM(done.vmCfg.VMName, done.diskCfgs)
		return a, tea.Batch(a.progress.Init(), a.retry)

	case diskDetachFromVMCancelMsg:
		a.screen = screenMain
		return a, nil
	}

	return a, cmd
}

// --- Disk Detach Screen ---

func (a App) updateDiskDetachScreen(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		if msg.String() == "esc" || msg.String() == "ctrl+c" {
			a.screen = screenMain
			return a, nil
		}
	}

	form, cmd := a.confirmForm.Update(msg)
	if f, ok := form.(*huh.Form); ok {
		a.confirmForm = f
	}

	if a.confirmForm.State == huh.StateCompleted {
		if *a.confirmValue {
			a.bgRunning = true
			a.bgSourceTab = tabDataDisks
			if *a.detachInstance == "__all__" {
				a.bgTitle = fmt.Sprintf("Detaching disk from %d instances...", len(a.activeDisk.status.Users))
				a.progress = newProgressModel(a.bgTitle)
				a.screen = screenProgress
				a.retry = a.cmdDetachDiskFromAll(a.activeDisk.cfg.Name)
				return a, tea.Batch(a.progress.Init(), a.retry)
			}
			a.bgTitle = "Detaching disk..."
			a.progress = newProgressModel("Detaching disk...")
			a.screen = screenProgress
			a.retry = a.cmdDetachDisk(a.activeDisk.cfg.Name, *a.detachInstance)
			return a, tea.Batch(a.progress.Init(), a.retry)
		}
		a.screen = screenMain
		return a, nil
	}

	return a, cmd
}

func (a App) viewDiskDetach() string {
	return titleStyle.Render("Detach Disk") + "\n\n" + a.confirmForm.View() + "\n" + dimStyle.Render("esc/ctrl+c cancel")
}

// --- Commands ---

// opDone turns the outcome of a core operation into the message that ends it, or
// into one that logs the user in and tries again.
func opDone(err error) tea.Msg {
	var auth *core.AuthError
	if errors.As(err, &auth) {
		return authNeededMsg{kind: string(auth.Kind)}
	}
	return progressDoneMsg{err: err}
}

// vmPlanMsg says what applying cfg would do.
type vmPlanMsg struct {
	cfg  config.Config
	plan core.VMPlan
	err  error
}

func (a *App) cmdPlanVM(cfg config.Config) tea.Cmd {
	c := a.core
	return func() tea.Msg {
		plan, err := c.PlanVM(context.Background(), cfg)
		return vmPlanMsg{cfg, plan, err}
	}
}

// cmdLaunchVM carries out the plan the user has approved. It does not replace a
// VM if the plan did not say so, as when the VM could not be read then.
func (a *App) cmdLaunchVM(cfg config.Config, approved core.VMPlan) tea.Cmd {
	c := a.core
	return func() tea.Msg {
		unexpected := false
		_, err := c.WithConfirm(func(q core.Question) bool {
			unexpected = q.Plan.Replaces() && !slices.Equal(q.Plan.Changes, approved.Changes)
			return !unexpected
		}).ApplyVM(context.Background(), cfg)
		if unexpected {
			err = fmt.Errorf("nothing was changed: this may now destroy VM '%s' and create it anew, which is not what you reviewed; edit the VM again to see why", cfg.VMName)
		}
		return opDone(err)
	}
}

func (a *App) cmdStartTunnels() tea.Cmd {
	name := a.activeConfig.VMName
	return func() tea.Msg {
		_, err := a.core.StartVM(context.Background(), name)
		return opDone(err)
	}
}

func (a *App) cmdStopVM() tea.Cmd {
	name := a.activeConfig.VMName
	return func() tea.Msg {
		return opDone(a.core.StopVM(context.Background(), name))
	}
}

func (a *App) cmdStopAll() tea.Cmd {
	return func() tea.Msg {
		// Failures of single VMs are already in the log.
		_, err := a.core.StopAll(context.Background())
		return opDone(err)
	}
}

func (a *App) cmdDestroyVM() tea.Cmd {
	name := a.activeConfig.VMName
	return func() tea.Msg {
		return opDone(a.core.DestroyVM(context.Background(), name))
	}
}

// --- Disk Commands ---

func (a *App) cmdCreateDisk(cfg config.DiskConfig) tea.Cmd {
	return func() tea.Msg {
		return opDone(a.core.CreateDisk(context.Background(), cfg))
	}
}

func (a *App) cmdImportDisk(cfg config.DiskConfig) tea.Cmd {
	return func() tea.Msg {
		_, err := a.core.ImportDisk(context.Background(), cfg)
		return opDone(err)
	}
}

func (a *App) cmdDeleteDisk(name string) tea.Cmd {
	return func() tea.Msg {
		return opDone(a.core.DeleteDisk(context.Background(), name))
	}
}

func (a *App) cmdResizeDisk(cfg config.DiskConfig) tea.Cmd {
	return func() tea.Msg {
		size, err := strconv.Atoi(cfg.SizeGB)
		if err != nil {
			return progressDoneMsg{err: err}
		}
		return opDone(a.core.ResizeDisk(context.Background(), cfg.Name, size))
	}
}

func (a *App) cmdAttachDisk(opts diskAttachDoneMsg) tea.Cmd {
	return func() tea.Msg {
		_, err := a.core.AttachDisk(context.Background(), core.AttachOptions{
			Disk:       opts.diskCfg.Name,
			VM:         opts.instanceName,
			Mode:       opts.mode,
			Mount:      opts.mount,
			MountPoint: opts.mountPoint,
			// The form offers formatting whatever the mode.
			Format: opts.formatDisk && opts.mount && opts.mode != "ro",
			FSType: opts.fsType,
			Owner:  opts.owner,
		})
		return opDone(err)
	}
}

func (a *App) cmdDetachDisk(disk, vm string) tea.Cmd {
	return func() tea.Msg {
		return opDone(a.core.DetachDisk(context.Background(), disk, vm))
	}
}

func (a *App) cmdDetachDisksFromVM(vm string, diskCfgs []config.DiskConfig) tea.Cmd {
	names := make([]string, len(diskCfgs))
	for i, d := range diskCfgs {
		names[i] = d.Name
	}
	return func() tea.Msg {
		// Unlike the failure of a single disk among several, that of the only
		// one is not in the log.
		res, err := a.core.DetachDisksFromVM(context.Background(), vm, names)
		if err == nil && len(res) == 1 {
			err = res[0].Err
		}
		return opDone(err)
	}
}

func (a *App) cmdDetachDiskFromAll(disk string) tea.Cmd {
	return func() tea.Msg {
		res, err := a.core.DetachDiskFromAll(context.Background(), disk)
		if err == nil && len(res) == 1 {
			err = res[0].Err
		}
		return opDone(err)
	}
}
