//go:build !linux || desktop

package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/vindhyadatascience/vmup/internal/core"
	"github.com/vindhyadatascience/vmup/internal/desktop"
)

// What is wrong with a copy is said at the field to blame.
func TestCopyRefused(t *testing.T) {
	here := t.TempDir()
	if err := os.WriteFile(filepath.Join(here, "a"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		direction     core.Direction
		local, remote string
		field, says   string
	}{
		{core.Upload, "", "~/", "files-local", "Choose a file or folder."},
		{core.Download, " ", "~/a", "files-local", "Choose a folder."},
		{core.Upload, filepath.Join(here, "none"), "~/", "files-local", "There is no such file or folder on this computer."},
		{core.Upload, filepath.Join(here, "a"), "", "files-remote", "Enter a path on the VM."},
	} {
		s := testScreen(desktop.State{})
		f := s.filesOf("a")
		f.local.Set(test.local)
		f.remote.Set(test.remote)
		if test.direction == core.Download {
			f.direction.Set("down")
		}
		_, err := core.CheckTransfer(core.TransferSpec{Direction: test.direction, Local: test.local, Remote: test.remote})
		if err == nil {
			t.Errorf("%+v is allowed", test)
			continue
		}
		field := f.refuse(err)
		says := map[string]*fluidui.Property[string]{"files-local": f.noLocal, "files-remote": f.noRemote}[field]
		if field != test.field || says.Get() != test.says || f.problem.Get() != "" {
			t.Errorf("%+v: %q at %q", test, says.Get(), field)
		}
		f.mend()
		if says.Get() != "" {
			t.Error("still wrong once mended")
		}
	}
	f := testScreen(desktop.State{}).filesOf("a")
	if field := f.refuse(errors.New("busy")); field != "" || f.problem.Get() == "" {
		t.Errorf("another problem is at %q", field)
	}
}

func TestEndedText(t *testing.T) {
	for _, test := range []struct {
		t     desktop.Terminal
		below bool
		want  string
	}{
		{desktop.Terminal{VM: "a"}, false, "The connection has ended."},
		{desktop.Terminal{VM: "a", ExitCode: 255}, true, "The connection below has ended with exit code 255."},
		{desktop.Terminal{}, false, "The shell has ended."},
	} {
		if got := endedText(test.t, test.below); got != test.want {
			t.Errorf("%q, want %q", got, test.want)
		}
	}
}
