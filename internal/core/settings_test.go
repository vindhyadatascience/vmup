package core

import (
	"path/filepath"
	"testing"

	"github.com/vindhyadatascience/vmup/internal/config"
)

// settingsSetup is setup without settings cached from an earlier test's home.
func settingsSetup(t *testing.T) *env {
	t.Helper()
	e := setup(t)
	noErr(t, config.SaveSettings(config.Settings{}))
	t.Cleanup(func() { _ = config.SaveSettings(config.Settings{}) })
	return e
}

func TestSettings(t *testing.T) {
	settingsSetup(t)
	wantEqual(t, "defaults", GetSettings(), Settings{DataDir: config.BaseDir(), ImageProject: config.DefaultImageProject})
	noErr(t, SetImageProject(" mine "))
	wantEqual(t, "image project", GetSettings().ImageProject, "mine")
	noErr(t, SetImageProject(""))
	wantEqual(t, "no image project", GetSettings().ImageProject, "")
}

func TestSetDataDir(t *testing.T) {
	e := settingsSetup(t)
	addVM(t, testConfig("a"))
	dir := filepath.Join(t.TempDir(), "data")

	e.Confirm = nil
	wantAs[*DeclinedError](t, e.SetDataDir(bg, dir, false))
	wantAs[*DeclinedError](t, e.SetDataDir(bg, dir, true))
	wantEqual(t, "unchanged", GetSettings().DataDir, config.BaseDir())

	var asked []Action
	e.Confirm = func(q Question) bool { asked = append(asked, q.Action); return true }
	wantAs[*InvalidConfigError](t, e.SetDataDir(bg, filepath.Join(config.BaseDir(), "sub"), false))

	unlock, err := e.lockVM("a", "apply")
	noErr(t, err)
	wantAs[*BusyError](t, e.SetDataDir(bg, dir, true))
	unlock()

	noErr(t, e.SetDataDir(bg, dir, true))
	wantEqual(t, "moved", GetSettings().DataDir, dir)
	_, err = LoadVM("a")
	noErr(t, err)

	noErr(t, e.SetDataDir(bg, "", false))
	wantEqual(t, "back to default", GetSettings().DataDir, config.BaseDir())
	_, err = LoadVM("a")
	wantAs[*NotFoundError](t, err)
	wantEqual(t, "asked", asked, []Action{ActionMoveData, ActionMoveData, ActionSwitchData})
}
