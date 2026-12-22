package pty

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// conPTY is a pseudoconsole (Windows 10 1809 and later).
type conPTY struct {
	in      *os.File // what the program reads
	out     *os.File // what the console draws
	process windows.Handle

	mu      sync.Mutex
	console windows.Handle // 0 once closed
	job     windows.Handle // holds the program and all it starts; likewise
}

func (c *conPTY) Read(b []byte) (int, error)  { return c.out.Read(b) }
func (c *conPTY) Write(b []byte) (int, error) { return c.in.Write(b) }

func coord(cols, rows int) windows.Coord { return windows.Coord{X: int16(cols), Y: int16(rows)} }

func open(cmd *exec.Cmd, cols, rows int) (_ device, err error) {
	if cmd.Err != nil {
		return nil, cmd.Err
	}
	if windows.NewLazySystemDLL("kernel32.dll").NewProc("CreatePseudoConsole").Find() != nil {
		return nil, errors.New("terminals in the app need Windows 10 version 1809 or later")
	}
	path, line := cmd.Path, windows.ComposeCommandLine(cmd.Args)
	if ext := strings.ToLower(filepath.Ext(path)); ext == ".cmd" || ext == ".bat" { // gcloud is
		system, err := windows.GetSystemDirectory()
		if err != nil {
			return nil, err
		}
		if line, err = batchLine(path, cmd.Args[1:]); err != nil {
			return nil, err
		}
		path = filepath.Join(system, "cmd.exe")
	}

	c := &conPTY{}
	defer func() {
		if err != nil {
			c.release()
		}
	}()
	var inRead, inWrite, outRead, outWrite windows.Handle
	if err := windows.CreatePipe(&inRead, &inWrite, nil, 0); err != nil {
		return nil, fmt.Errorf("create a pipe: %w", err)
	}
	defer windows.CloseHandle(inRead) // the console has its own copy
	c.in = os.NewFile(uintptr(inWrite), "console input")
	if err := windows.CreatePipe(&outRead, &outWrite, nil, 0); err != nil {
		return nil, fmt.Errorf("create a pipe: %w", err)
	}
	defer windows.CloseHandle(outWrite)
	c.out = os.NewFile(uintptr(outRead), "console output")
	if err := windows.CreatePseudoConsole(coord(cols, rows), inRead, outWrite, 0, &c.console); err != nil {
		return nil, fmt.Errorf("create a console: %w", err)
	}

	if c.job, err = windows.CreateJobObject(nil, nil); err != nil {
		return nil, fmt.Errorf("create a job: %w", err)
	}
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(c.job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		return nil, fmt.Errorf("set up a job: %w", err)
	}

	attrs, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return nil, err
	}
	defer attrs.Delete()
	// The value of this attribute is the handle itself, not a pointer to it.
	console := *(*unsafe.Pointer)(unsafe.Pointer(&c.console))
	if err := attrs.Update(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, console, unsafe.Sizeof(c.console)); err != nil {
		return nil, err
	}
	start := windows.StartupInfoEx{ProcThreadAttributeList: attrs.List()}
	start.Cb = uint32(unsafe.Sizeof(start))
	start.Flags = windows.STARTF_USESTDHANDLES // none, or it might get ours instead of the console

	path16, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	line16, err := windows.UTF16PtrFromString(line)
	if err != nil {
		return nil, err
	}
	var dir16 *uint16
	if cmd.Dir != "" {
		if dir16, err = windows.UTF16PtrFromString(cmd.Dir); err != nil {
			return nil, err
		}
	}
	env, err := envBlock(cmd.Environ())
	if err != nil {
		return nil, err
	}
	var info windows.ProcessInformation
	const flags = windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_UNICODE_ENVIRONMENT | windows.CREATE_SUSPENDED
	if err := windows.CreateProcess(path16, line16, nil, nil, false, flags, &env[0], dir16, &start.StartupInfo, &info); err != nil {
		return nil, &os.PathError{Op: "start", Path: cmd.Path, Err: err}
	}
	defer windows.CloseHandle(info.Thread)
	c.process = info.Process
	// It waits, so that it cannot start anything outside of the job.
	err = windows.AssignProcessToJobObject(c.job, info.Process)
	if err == nil {
		_, err = windows.ResumeThread(info.Thread)
	}
	if err != nil {
		_ = windows.TerminateProcess(info.Process, 1)
		return nil, fmt.Errorf("start %s: %w", cmd.Path, err)
	}
	return c, nil
}

// envBlock returns env as CreateProcess takes it: sorted, each ending in a zero,
// with one more at the end. cmd.Environ has removed duplicates.
func envBlock(env []string) ([]uint16, error) {
	env = slices.Clone(env)
	slices.SortFunc(env, func(a, b string) int { return strings.Compare(strings.ToUpper(a), strings.ToUpper(b)) })
	var block []uint16
	for _, kv := range env {
		s, err := windows.UTF16FromString(kv)
		if err != nil {
			return nil, err
		}
		block = append(block, s...)
	}
	if len(block) == 0 {
		block = append(block, 0)
	}
	return append(block, 0), nil
}

func (c *conPTY) resize(cols, rows int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.console == 0 {
		return nil
	}
	return windows.ResizePseudoConsole(c.console, coord(cols, rows))
}

func (c *conPTY) wait() int {
	_, _ = windows.WaitForSingleObject(c.process, windows.INFINITE)
	code := uint32(1)
	_ = windows.GetExitCodeProcess(c.process, &code)
	c.closeConsole() // which ends Read, after what it still has to draw
	return int(int32(code))
}

// closeConsole tells the programs in the console that it is going away. It may
// take until the last output has been read.
func (c *conPTY) closeConsole() {
	c.mu.Lock()
	console := c.console
	c.console = 0
	c.mu.Unlock()
	if console != 0 {
		go windows.ClosePseudoConsole(console)
	}
}

func (c *conPTY) hangup() { c.closeConsole() }

func (c *conPTY) kill() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.job != 0 {
		_ = windows.TerminateJobObject(c.job, 1)
	}
}

func (c *conPTY) busy() bool { return false }

func (c *conPTY) Close() error {
	c.release()
	return nil
}

// release closes whatever there is.
func (c *conPTY) release() {
	c.closeConsole()
	for _, f := range []*os.File{c.in, c.out} {
		if f != nil {
			_ = f.Close()
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.job != 0 {
		_ = windows.CloseHandle(c.job)
		c.job = 0
	}
	if c.process != 0 {
		_ = windows.CloseHandle(c.process)
		c.process = 0
	}
}
