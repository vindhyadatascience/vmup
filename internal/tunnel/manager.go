package tunnel

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/vindhyadatascience/vmup/internal/config"
)

type Manager struct {
	mu        sync.Mutex
	processes map[string]map[string]*os.Process // vmName → (portKey → process)

	// foreign holds the PIDs of tunnels another running vmup opened and Refresh
	// picked up. StopTransferTunnels leaves those alone.
	foreign map[int]bool
}

func NewManager() *Manager {
	m := &Manager{
		processes: make(map[string]map[string]*os.Process),
		foreign:   make(map[int]bool),
	}
	m.recoverTunnels(false)
	return m
}

func (m *Manager) isAlive(proc *os.Process) bool {
	return isProcessAlive(proc)
}

func pidFilePath(vmName, local, remote string) string {
	return filepath.Join(config.ProjectDir(vmName), fmt.Sprintf("tunnel-%s-%s.pid", local, remote))
}

func writePIDFile(path string, pid int) {
	// Rename into place: other vmup processes scan these files and would drop
	// a half-written one as corrupt.
	tmp := fmt.Sprintf("%s.%d.tmp", path, os.Getpid())
	if err := os.WriteFile(tmp, []byte(strconv.Itoa(pid)), 0o644); err != nil {
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
	}
}

func removePIDFile(path string) {
	_ = os.Remove(path)
}

func isPortBound(localPort string) bool {
	ln, err := net.Listen("tcp", "127.0.0.1:"+localPort)
	if err != nil {
		return true // port is in use
	}
	ln.Close()
	return false
}

// bindGrace is how long a live tunnel may go without binding its local port
// before its PID file counts as stale.
const bindGrace = time.Minute

// Refresh brings the manager up to date with the PID files, the record every
// running vmup shares: it forgets tunnels that have ended and picks up ones
// another vmup started since.
func (m *Manager) Refresh() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.refreshLocked()
}

func (m *Manager) refreshLocked() {
	for vmName := range m.processes {
		m.pruneLocked(vmName)
	}
	m.recoverTunnels(true)
}

// pruneLocked forgets the VM's tunnels whose process has ended.
func (m *Manager) pruneLocked(vmName string) {
	tunnels := m.processes[vmName]
	for key, proc := range tunnels {
		if !m.isAlive(proc) {
			m.removeStalePID(vmName, key, proc.Pid)
			delete(m.foreign, proc.Pid)
			delete(tunnels, key)
		}
	}
	if len(tunnels) == 0 {
		delete(m.processes, vmName)
	}
}

// recoverTunnels scans project directories for PID files and recovers live
// tunnels, marking them foreign if asked. The caller holds m.mu.
func (m *Manager) recoverTunnels(foreign bool) {
	for _, vmName := range config.ListProjects() {
		projDir := config.ProjectDir(vmName)
		entries, err := os.ReadDir(projDir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !strings.HasPrefix(e.Name(), "tunnel-") || !strings.HasSuffix(e.Name(), ".pid") {
				continue
			}

			pidPath := filepath.Join(projDir, e.Name())

			// Parse port pair from filename: tunnel-{local}-{remote}.pid
			name := strings.TrimPrefix(e.Name(), "tunnel-")
			name = strings.TrimSuffix(name, ".pid")
			parts := strings.SplitN(name, "-", 2)
			if len(parts) != 2 {
				removePIDFile(pidPath)
				continue
			}
			localPort, remotePort := parts[0], parts[1]

			key := fmt.Sprintf("%s:%s", localPort, remotePort)
			if _, known := m.processes[vmName][key]; known {
				continue
			}

			data, err := os.ReadFile(pidPath)
			if err != nil {
				removePIDFile(pidPath)
				continue
			}

			pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
			if err != nil {
				removePIDFile(pidPath)
				continue
			}

			proc, err := os.FindProcess(pid)
			if err != nil || !isProcessAlive(proc) {
				removePIDFile(pidPath)
				continue
			}

			if !isPortBound(localPort) {
				// It may still be connecting; only an old file is stale.
				if info, err := e.Info(); err != nil || time.Since(info.ModTime()) > bindGrace {
					removePIDFile(pidPath)
				}
				continue
			}

			if m.processes[vmName] == nil {
				m.processes[vmName] = make(map[string]*os.Process)
			}
			m.processes[vmName][key] = proc
			if foreign {
				m.foreign[proc.Pid] = true
			}
		}
	}
}

// localPortOwner returns the VM name that owns a tunnel on the given local port, or empty string.
func (m *Manager) localPortOwner(localPort string) string {
	for vmName, tunnels := range m.processes {
		for key, proc := range tunnels {
			local := strings.SplitN(key, ":", 2)[0]
			if local == localPort && m.isAlive(proc) {
				return vmName
			}
		}
	}
	return ""
}

// removeStalePID removes the tunnel's PID file, unless another vmup has since
// started a new tunnel on the same ports and the file now names that one.
func (m *Manager) removeStalePID(vmName, key string, pid int) {
	parts := strings.SplitN(key, ":", 2)
	if len(parts) != 2 {
		return
	}
	path := pidFilePath(vmName, parts[0], parts[1])
	if data, err := os.ReadFile(path); err == nil && strings.TrimSpace(string(data)) == strconv.Itoa(pid) {
		removePIDFile(path)
	}
}

// TransferRemotePort marks a tunnel as a transfer tunnel: it forwards the VM's
// SSH port rather than an application port, so native tools (scp, rsync, sftp,
// VS Code Remote-SSH) can reach the VM at localhost:<local>.
const TransferRemotePort = "22"

// reserveLocalPort verifies that no vmup tunnel and no external process already
// holds localPort.
func (m *Manager) reserveLocalPort(vmName, localPort string) error {
	m.mu.Lock()
	m.refreshLocked()
	if owner := m.localPortOwner(localPort); owner != "" {
		m.mu.Unlock()
		if owner == vmName {
			return fmt.Errorf("port %s already tunneled for this VM", localPort)
		}
		return fmt.Errorf("port %s already in use by tunnel for %s", localPort, owner)
	}
	m.mu.Unlock()

	// Check if port is bound by an external process
	ln, err := net.Listen("tcp", "127.0.0.1:"+localPort)
	if err != nil {
		return fmt.Errorf("port %s already in use by another process", localPort)
	}
	ln.Close()
	return nil
}

// launch starts a gcloud tunnel process, waits for it to bind the local port,
// and records it so it can be counted, recovered, and stopped later.
func (m *Manager) launch(vmName string, pp config.PortPair, args []string) error {
	cmd := exec.Command("gcloud", args...)
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	setSysProcAttr(cmd)

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start tunnel %s:%s: %w", pp.Local, pp.Remote, err)
	}

	// Verify the tunnel process stays alive and binds the local port.
	// This catches immediate failures (auth errors, connection refused).
	const verifyChecks = 10
	const verifyInterval = 500 * time.Millisecond
	for i := 0; i < verifyChecks; i++ {
		time.Sleep(verifyInterval)
		if !isProcessAlive(cmd.Process) {
			go cmd.Wait() // reap
			return fmt.Errorf("tunnel %s:%s process exited prematurely", pp.Local, pp.Remote)
		}
		if isPortBound(pp.Local) {
			break
		}
	}

	// Reap the child process when it exits to prevent zombies.
	go cmd.Wait()

	key := fmt.Sprintf("%s:%s", pp.Local, pp.Remote)
	m.mu.Lock()
	if m.processes[vmName] == nil {
		m.processes[vmName] = make(map[string]*os.Process)
	}
	m.processes[vmName][key] = cmd.Process
	m.mu.Unlock()

	writePIDFile(pidFilePath(vmName, pp.Local, pp.Remote), cmd.Process.Pid)

	return nil
}

func (m *Manager) StartTunnel(cfg config.Config, pp config.PortPair) error {
	if err := m.reserveLocalPort(cfg.VMName, pp.Local); err != nil {
		return err
	}

	args := []string{
		"compute", "ssh", cfg.VMName,
		"--project", cfg.ProjectID,
		"--zone", cfg.Zone,
		"--tunnel-through-iap",
		"--", "-L", fmt.Sprintf("%s:localhost:%s", pp.Local, pp.Remote),
		"-N",
		"-o", "ServerAliveInterval=30",
		"-o", "ServerAliveCountMax=3",
	}

	return m.launch(cfg.VMName, pp, args)
}

// StartTransferTunnel opens a raw IAP TCP tunnel to the VM's SSH port so native
// file-transfer tools can reach it at localhost:localPort.
//
// This deliberately uses start-iap-tunnel rather than the `compute ssh -L` form
// StartTunnel uses: forwarding a port over SSH would nest the caller's scp/rsync
// session inside a second SSH session, encrypting the payload twice at exactly
// the moment throughput matters most. start-iap-tunnel forwards raw TCP to sshd,
// leaving a single layer.
func (m *Manager) StartTransferTunnel(cfg config.Config, localPort string) error {
	if err := m.reserveLocalPort(cfg.VMName, localPort); err != nil {
		return err
	}

	args := []string{
		"compute", "start-iap-tunnel", cfg.VMName, TransferRemotePort,
		"--project", cfg.ProjectID,
		"--zone", cfg.Zone,
		"--local-host-port=localhost:" + localPort,
	}

	pp := config.PortPair{Local: localPort, Remote: TransferRemotePort}
	return m.launch(cfg.VMName, pp, args)
}

// FreeTransferPort returns the first unbound local port at or above start.
func (m *Manager) FreeTransferPort(start int) string {
	m.mu.Lock()
	defer m.mu.Unlock()

	for p := start; p < start+50; p++ {
		s := strconv.Itoa(p)
		if !isPortBound(s) && m.localPortOwner(s) == "" {
			return s
		}
	}
	return strconv.Itoa(start)
}

// TransferTunnelPort returns the local port of the VM's live transfer tunnel,
// or an empty string if it has none.
func (m *Manager) TransferTunnelPort(vmName string) string {
	m.mu.Lock()
	defer m.mu.Unlock()

	for key, proc := range m.processes[vmName] {
		parts := strings.SplitN(key, ":", 2)
		if len(parts) == 2 && parts[1] == TransferRemotePort && m.isAlive(proc) {
			return parts[0]
		}
	}
	return ""
}

// ReuseTransferTunnel is TransferTunnelPort for a caller about to use the
// tunnel: from here on this process owns it and StopTransferTunnels closes it.
func (m *Manager) ReuseTransferTunnel(vmName string) string {
	port := m.TransferTunnelPort(vmName)
	if port != "" {
		m.mu.Lock()
		if proc := m.processes[vmName][port+":"+TransferRemotePort]; proc != nil {
			delete(m.foreign, proc.Pid)
		}
		m.mu.Unlock()
	}
	return port
}

// StopTransferTunnel closes the VM's transfer tunnel, whichever process opened it.
func (m *Manager) StopTransferTunnel(vmName string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.refreshLocked()
	m.stopTransferLocked(vmName, func(*os.Process) bool { return true })
}

// StopTransferTunnels closes every transfer tunnel except those another running
// vmup opened, leaving service tunnels running. Service tunnels are meant to outlive the vmup process (that is what
// recoverTunnels exists for); a transfer tunnel is tied to one task and would
// otherwise linger, holding a local port that the next transfer wants.
func (m *Manager) StopTransferTunnels() {
	m.mu.Lock()
	defer m.mu.Unlock()

	for vmName := range m.processes {
		m.stopTransferLocked(vmName, func(proc *os.Process) bool { return !m.foreign[proc.Pid] })
	}
}

func (m *Manager) stopTransferLocked(vmName string, which func(*os.Process) bool) {
	tunnels := m.processes[vmName]
	for key, proc := range tunnels {
		local, remote, _ := strings.Cut(key, ":")
		if remote != TransferRemotePort || !which(proc) {
			continue
		}
		_ = killProcessTree(proc)
		removePIDFile(pidFilePath(vmName, local, remote))
		delete(tunnels, key)
	}
	if len(tunnels) == 0 {
		delete(m.processes, vmName)
	}
}

func (m *Manager) StartAll(cfg config.Config) []error {
	var errs []error
	for _, pp := range cfg.PortMappings() {
		if err := m.StartTunnel(cfg, pp); err != nil {
			errs = append(errs, err)
		}
	}
	return errs
}

func (m *Manager) StopAll(vmName string) {
	m.mu.Lock()
	m.refreshLocked()
	if tunnels, ok := m.processes[vmName]; ok {
		for key, proc := range tunnels {
			_ = killProcessTree(proc)
			m.removeStalePID(vmName, key, proc.Pid)
			delete(m.foreign, proc.Pid)
			delete(tunnels, key)
		}
		delete(m.processes, vmName)
	}
	m.mu.Unlock()

	// Fallback: kill any lingering gcloud ssh processes for this VM
	killByName(vmName)
}

// StopTunnel closes one of the VM's tunnels, whichever process opened it.
func (m *Manager) StopTunnel(vmName string, pp config.PortPair) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.refreshLocked()
	key := pp.Local + ":" + pp.Remote
	proc, ok := m.processes[vmName][key]
	if !ok {
		return
	}
	_ = killProcessTree(proc)
	m.removeStalePID(vmName, key, proc.Pid)
	delete(m.foreign, proc.Pid)
	delete(m.processes[vmName], key)
	if len(m.processes[vmName]) == 0 {
		delete(m.processes, vmName)
	}
}

func (m *Manager) ActivePIDsForVM(vmName string) map[string]int {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.pruneLocked(vmName)
	pids := make(map[string]int, len(m.processes[vmName]))
	for key, proc := range m.processes[vmName] {
		pids[key] = proc.Pid
	}
	return pids
}

func (m *Manager) TunnelCount(vmName string) int {
	return len(m.ActivePIDsForVM(vmName))
}

func (m *Manager) ActivePIDs() map[string]int {
	m.mu.Lock()
	defer m.mu.Unlock()

	pids := make(map[string]int)
	for vmName := range m.processes {
		m.pruneLocked(vmName)
		for key, proc := range m.processes[vmName] {
			pids[key] = proc.Pid
		}
	}
	return pids
}
