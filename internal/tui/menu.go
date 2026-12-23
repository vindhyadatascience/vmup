package tui

type menuAction int

const (
	actionLaunch menuAction = iota
	actionEdit
	actionInfo
	actionStartTunnels
	actionStopTunnels
	actionSSH
	actionSSHWindow
	actionTransfer
	actionTransferTunnel
	actionDestroy
	actionStopAll
	actionAttachDiskToVM
	actionDetachDiskFromVM
	actionQuit
)

type backToMenuMsg struct{}

// terminalOpenedMsg says how opening a window of another terminal went.
type terminalOpenedMsg struct {
	name string
	err  error
}
