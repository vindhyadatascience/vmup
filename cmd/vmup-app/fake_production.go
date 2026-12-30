//go:build production && (!linux || desktop)

package main

import (
	"errors"
	"os"

	"github.com/vindhyadatascience/vmup/internal/core"
	"github.com/vindhyadatascience/vmup/internal/desktop"
)

// newCore returns the real thing. It refuses to when asked for the pretend one,
// which production builds do not have, rather than touch real VMs.
func newCore(*desktop.Hooks) (*core.Core, func(), error) {
	if mode := os.Getenv(fakeEnv); mode != "" && mode != "0" {
		return nil, nil, errors.New(fakeEnv + " needs a development build")
	}
	return core.New("app"), func() {}, nil
}
