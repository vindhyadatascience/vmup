package tui

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/vindhyadatascience/vmup/internal/config"
	"github.com/vindhyadatascience/vmup/internal/core"
	"github.com/vindhyadatascience/vmup/internal/fakecloud"
)

// review fills in the edit form with a boot disk size and returns the review.
func review(t *testing.T, c *core.Core, size string) App {
	t.Helper()
	cfg, err := core.LoadVM("analysis")
	if err != nil {
		t.Fatal(err)
	}
	cfg.BootDiskSize = size
	app := *NewApp(c)
	app.editMode = true
	app.config = newEditConfigModel(c, cfg)
	app.screen = screenConfig
	model, cmd := app.updateConfig(configDoneMsg{cfg: cfg})
	if v := model.View(); !strings.Contains(v, "Checking what this would change") {
		t.Errorf("before the plan is known: %s", v)
	}
	// Nothing can be confirmed yet.
	if early, _ := model.Update(tea.KeyMsg{Type: tea.KeyEnter}); early.(App).screen != screenConfirmCreate {
		t.Error("confirmed without a plan")
	}
	msg := cmd().(vmPlanMsg)
	stale := msg
	stale.cfg.BootDiskSize = "1"
	model, _ = model.Update(stale)
	if model.(App).vmPlan != nil {
		t.Error("took the plan for something else")
	}
	model, _ = model.Update(msg)
	return model.(App)
}

func newCloud(t *testing.T) (*core.Core, *fakecloud.Cloud) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	c, cloud, err := fakecloud.New(home, "tui")
	if err != nil {
		t.Fatal(err)
	}
	cloud.Delay = 0
	return c, cloud
}

func bootGB(t *testing.T, cloud *fakecloud.Cloud) int {
	t.Helper()
	_, size, err := cloud.BootDisk(context.Background(), config.Config{VMName: "analysis", ProjectID: fakecloud.Project, Zone: "us-central1-a"})
	if err != nil {
		t.Fatal(err)
	}
	return size
}

func TestReviewGrowsBootDisk(t *testing.T) {
	c, cloud := newCloud(t)
	app := review(t, c, "50")
	v := app.View()
	if !strings.Contains(v, "boot disk size: 20 → 50") || strings.Contains(v, "DESTROY") || !strings.Contains(v, "update the VM?") {
		t.Errorf("review: %s", v)
	}
	if msg := app.cmdLaunchVM(app.activeConfig, *app.vmPlan)().(progressDoneMsg); msg.err != nil {
		t.Fatal(msg.err)
	}
	if size := bootGB(t, cloud); size != 50 {
		t.Errorf("the boot disk has %d GB", size)
	}
}

func TestReviewWarnsOfReplacement(t *testing.T) {
	c, cloud := newCloud(t)
	app := review(t, c, "10")
	v := app.View()
	for _, want := range []string{"boot disk size: 20 → 10  (recreates the VM)", "may DESTROY the VM", "Destroy and recreate VM 'analysis'?"} {
		if !strings.Contains(v, want) {
			t.Errorf("the review does not say %q: %s", want, v)
		}
	}
	// Enter alone says no.
	if *app.confirmValue {
		t.Error("yes is the default")
	}

	// Not if the plan the user saw did not say so.
	msg := app.cmdLaunchVM(app.activeConfig, core.VMPlan{})().(progressDoneMsg)
	if msg.err == nil || !strings.Contains(msg.err.Error(), "not what you reviewed") || bootGB(t, cloud) != 20 {
		t.Errorf("error %v, boot disk %d GB", msg.err, bootGB(t, cloud))
	}
	if msg := app.cmdLaunchVM(app.activeConfig, *app.vmPlan)().(progressDoneMsg); msg.err != nil || bootGB(t, cloud) != 10 {
		t.Errorf("error %v, boot disk %d GB", msg.err, bootGB(t, cloud))
	}
}
