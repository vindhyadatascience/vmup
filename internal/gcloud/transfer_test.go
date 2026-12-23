//go:build !windows

package gcloud

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vindhyadatascience/vmup/internal/config"
)

// fakeGCloud puts a gcloud on PATH that runs script.
func fakeGCloud(t *testing.T, script string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "gcloud"), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestRunSCPProgress(t *testing.T) {
	fakeGCloud(t, `[ -t 1 ] && echo terminal || echo pipe
case "$*" in *BatchMode=yes*) echo batch;; esac
[ -t 0 ] && echo can ask
exit 3`)
	for progress, want := range map[bool]string{false: "pipe\n", true: "terminal\nbatch\n"} {
		var out bytes.Buffer
		err := RunSCP(context.Background(), config.Config{VMName: "vm"}, TransferSpec{Progress: progress}, &out)
		if got := strings.ReplaceAll(out.String(), "\r", ""); got != want {
			t.Errorf("progress %v: output %q, want %q", progress, got, want)
		}
		if err == nil || err.Error() != "exit status 3" {
			t.Errorf("progress %v: error %v", progress, err)
		}
	}
}

func TestRunSCPCancel(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "child-survived")
	fakeGCloud(t, "(sleep 1; touch '"+marker+"') & wait")
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := RunSCP(ctx, config.Config{VMName: "vm"}, TransferSpec{Progress: true}, &bytes.Buffer{}); err == nil {
		t.Error("no error")
	}
	time.Sleep(1200 * time.Millisecond)
	if _, err := os.Stat(marker); err == nil {
		t.Error("a child process outlived the cancelled transfer")
	}
}
