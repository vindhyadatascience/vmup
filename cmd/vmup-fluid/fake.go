//go:build !production && (!linux || desktop)

package main

import (
	"fmt"
	"log"
	"os"
	"time"

	"github.com/vindhyadatascience/vmup/internal/config"
	"github.com/vindhyadatascience/vmup/internal/core"
	"github.com/vindhyadatascience/vmup/internal/desktop"
	"github.com/vindhyadatascience/vmup/internal/fakecloud"
)

// newCore returns the real thing, or with VMUP_FAKE_CLOUD=1 the pretend Google
// Cloud that the browser test mode of cmd/vmup-app has (see TESTING.md), and
// changes hooks to match. With "slow" reading the VMs takes a while, "empty" has
// none, and "many" has more of them. "setup" is not logged in and logging in takes
// a few seconds, "setup-fails" is the same but the first login fails, and "install"
// has neither the gcloud command line nor VMs. Call done at the end.
func newCore(hooks *desktop.Hooks) (c *core.Core, done func(), err error) {
	mode := os.Getenv(fakeEnv)
	switch mode {
	case "", "0":
		return core.New("app"), func() {}, nil
	case "1", "slow", "empty", "many", "setup", "setup-fails", "install":
	default:
		return nil, nil, fmt.Errorf("%s is %q; use 1, slow, empty, many, setup, setup-fails or install", fakeEnv, mode)
	}
	home, err := os.MkdirTemp("", "vmup-fake-")
	if err != nil {
		return nil, nil, err
	}
	done = func() { _ = os.RemoveAll(home) }
	open := fakecloud.New
	if mode == "empty" || mode == "install" {
		open = fakecloud.NewEmpty
	}
	c, cloud, err := open(home, "app")
	if err == nil {
		err = fakecloud.Hooks(hooks, cloud)
	}
	if err != nil {
		done()
		return nil, nil, err
	}
	if err := arrange(cloud, mode); err != nil {
		done()
		return nil, nil, err
	}
	// Something neutral for the screenshots.
	if err := core.SetImageProject("example-images"); err != nil {
		done()
		return nil, nil, err
	}
	log.Print("using a pretend Google Cloud with its files in ", home)
	return c, done, nil
}

func arrange(cloud *fakecloud.Cloud, mode string) error {
	switch mode {
	case "slow":
		cloud.ReadDelay = 20 * time.Second
	case "install":
		cloud.NoGCloud = true
	case "setup", "setup-fails":
		cloud.LoginTime = 4 * time.Second
		if mode == "setup-fails" {
			cloud.FailLogins = 1
		}
		cloud.SetLogin(core.AuthLogin, false)
		cloud.SetLogin(core.AuthADC, false)
	case "many":
		for _, vm := range [][4]string{
			{"single-cell-rna-seq-integration-benchmark-2026", "n2-highmem-32", "8787:8787,8888:8888,6006:6006", "RUNNING"},
			{"genome-browser", "e2-small", "8080:80", "TERMINATED"},
			{"imaging-pipeline", "n2-standard-16", "", "SUSPENDED"},
			{"proteomics", "e2-standard-8", "8788:8787", "TERMINATED"},
			{"shiny-demo", "e2-small", "3838:3838", "TERMINATED"},
			{"teaching-2027", "e2-standard-4", "8789:8787", "STOPPING"},
			{"variant-calling", "n2-highmem-16", "", "TERMINATED"},
		} {
			if err := cloud.AddVM(vm[0], vm[1], vm[2], vm[3]); err != nil {
				return err
			}
		}
		for _, d := range []struct {
			name, kind, size, zone string
			users                  map[string]string
		}{
			{"genomes-reference", "pd-standard", "2000", "", map[string]string{"analysis": "ro", "single-cell-rna-seq-integration-benchmark-2026": "ro"}},
			{"imaging-raw", "pd-standard", "4000", "", nil},
			{"notebooks", "pd-balanced", "20", "", nil},
			{"single-cell-rna-seq-integration-benchmark-2026-results", "pd-ssd", "500", "", nil},
			{"teaching-eu", "pd-balanced", "50", "europe-west1-b", nil},
		} {
			if err := cloud.AddDisk(config.DiskConfig{Name: d.name, DiskType: d.kind, SizeGB: d.size, Zone: d.zone, Formatted: "true"}, d.users); err != nil {
				return err
			}
		}
	}
	return nil
}
