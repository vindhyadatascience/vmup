//go:build !production && (!linux || desktop)

package main

import (
	"fmt"
	"log"
	"os"
	"time"

	"github.com/vindhyadatascience/vmup/internal/core"
	"github.com/vindhyadatascience/vmup/internal/desktop"
	"github.com/vindhyadatascience/vmup/internal/fakecloud"
)

// newCore returns the real thing, or with VMUP_FAKE_CLOUD=1 the pretend Google
// Cloud that the browser test mode of cmd/vmup-app has (see TESTING.md), and
// changes hooks to match. With "slow" reading the VMs takes a while. Call done
// at the end.
func newCore(hooks *desktop.Hooks) (c *core.Core, done func(), err error) {
	mode := os.Getenv(fakeEnv)
	switch mode {
	case "", "0":
		return core.New("app"), func() {}, nil
	case "1", "slow":
	default:
		return nil, nil, fmt.Errorf("%s is %q; use 1 or slow", fakeEnv, mode)
	}
	home, err := os.MkdirTemp("", "vmup-fake-")
	if err != nil {
		return nil, nil, err
	}
	done = func() { _ = os.RemoveAll(home) }
	c, cloud, err := fakecloud.New(home, "app")
	if err == nil {
		err = fakecloud.Hooks(hooks, cloud)
	}
	if err != nil {
		done()
		return nil, nil, err
	}
	if mode == "slow" {
		cloud.ReadDelay = 20 * time.Second
	}
	log.Print("using a pretend Google Cloud with its files in ", home)
	return c, done, nil
}
