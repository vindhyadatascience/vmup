package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/vindhyadatascience/vmup/internal/config"
)

// errLocked is returned by tryLock when somebody else holds the lock.
var errLocked = errors.New("locked")

// lockVM takes the VM's lock, shared by every vmup process using this data
// directory, and returns the function that releases it. If the lock is taken it
// returns *BusyError at once.
func (c *Core) lockVM(name, action string) (func(), error) {
	return c.lock("vm-"+name, "VM "+name, action)
}

// lockDisk is lockVM for a data disk.
func (c *Core) lockDisk(name, action string) (func(), error) {
	return c.lock("disk-"+name, "disk "+name, action)
}

// lock is an advisory lock on DataDir/locks/<key>.lock. The operating system
// drops it when the process ends, however it ends, so a crash never leaves a
// stale one. The file itself stays: removing it would let two processes lock
// different files under the same name.
func (c *Core) lock(key, resource, action string) (func(), error) {
	dir := filepath.Join(config.DataDir(), "locks")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("lock %s: %w", resource, err)
	}
	f, err := os.OpenFile(filepath.Join(dir, key+".lock"), os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return nil, fmt.Errorf("lock %s: %w", resource, err)
	}

	if err := tryLock(f); err != nil {
		defer f.Close()
		if !errors.Is(err, errLocked) {
			return nil, fmt.Errorf("lock %s: %w", resource, err)
		}
		busy := &BusyError{Resource: resource}
		if data, err := io.ReadAll(f); err == nil {
			// Empty if the holder has only just taken the lock.
			_ = json.Unmarshal(data, &busy.Holder)
		}
		return nil, busy
	}

	// Who holds the lock is only informative, so failing to say is no error.
	_ = f.Truncate(0)
	if data, err := json.Marshal(Holder{PID: os.Getpid(), FrontEnd: c.FrontEnd, Action: action, Since: time.Now()}); err == nil {
		_, _ = f.WriteAt(data, 0)
	}
	return func() {
		_ = f.Truncate(0)
		_ = f.Close() // releases the lock
	}, nil
}
