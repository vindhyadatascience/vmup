//go:build !linux || desktop

package main

import (
	"bytes"
	"context"
	"errors"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// noGPU are what the app says when the machine cannot show it, as opposed to
// when the app is broken.
var noGPU = []string{
	"hardware GPU required",
	"GPU device could not be verified",
	"cannot open display",
	"Failed to open display",
}

// TestFirstFrame builds the app as a development build, starts it on the pretend
// cloud and looks at the first frame it draws. The window stays off the screen.
//
// It is skipped where there is no GPU, unless VMUP_NEED_SHOT=1. On Linux and
// Windows WAILS_FLUIDUI_SOFTWARE=1 draws without one. On Linux it also needs a
// display and is skipped without.
func TestFirstFrame(t *testing.T) { firstFrame(t, "VMUP_OFFSCREEN=1") }

// TestFirstFrameWithoutSessionBus shows the window, since without one on the screen
// there is no tray icon, which is what needs the bus.
func TestFirstFrameWithoutSessionBus(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("only Linux has one")
	}
	firstFrame(t, "VMUP_OFFSCREEN=", "DBUS_SESSION_BUS_ADDRESS=unix:path="+filepath.Join(t.TempDir(), "none"))
}

func firstFrame(t *testing.T, env ...string) {
	t.Helper()
	if testing.Short() {
		t.Skip("builds and runs the app")
	}
	skip := t.Skipf
	if os.Getenv("VMUP_NEED_SHOT") == "1" {
		skip = t.Fatalf
	}
	if runtime.GOOS == "linux" && os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		skip("no display")
	}

	dir := t.TempDir()
	bin := filepath.Join(dir, "vmup-app")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	// As the Taskfile builds it: with cgo on macOS unless that is off, without
	// elsewhere, whatever this test was built with.
	build := exec.Command("go", "build", "-o", bin)
	if runtime.GOOS != "darwin" || os.Getenv("CGO_ENABLED") == "0" {
		build.Args = append(build.Args, "-tags", "desktop,purego")
		build.Env = append(os.Environ(), "CGO_ENABLED=0")
	}
	build.Args = append(build.Args, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}

	home, shot := t.TempDir(), filepath.Join(dir, "shot.png")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin)
	cmd.Env = append(os.Environ(), "WAILS_SHOT="+shot, "VMUP_FAKE_CLOUD=1", "VMUP_THEME=light", "VMUP_SIZE=",
		"HOME="+home, "USERPROFILE="+home,
		"CI=1",      // or a failure waits for someone to read a dialog
		"TERM=dumb") // or it asks the login shell for its environment
	cmd.Env = append(cmd.Env, env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		for _, reason := range noGPU {
			if bytes.Contains(out, []byte(reason)) {
				skip("the app cannot be shown here:\n%s", out)
			}
		}
		if ctx.Err() != nil {
			err = errors.Join(err, errors.New("it drew nothing in a minute"))
		}
		t.Fatalf("%v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(home, ".vmup")); !os.IsNotExist(err) {
		t.Errorf("it used the user's own data directory: %v", err)
	}

	f, err := os.Open(shot)
	if err != nil {
		t.Fatalf("no picture: %v\n%s", err, out)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	size := img.Bounds()
	if size.Dx() < 720 || size.Dy() < 460 {
		t.Errorf("the picture is %v, less than the smallest window", size)
	}
	pixels := map[color.NRGBA]int{}
	for y := size.Min.Y; y < size.Max.Y; y++ {
		for x := size.Min.X; x < size.Max.X; x++ {
			pixels[color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)]++
		}
	}
	theme := look().Light
	for what, c := range map[string]color.NRGBA{"page": theme.Background, "sidebar": theme.Sidebar} {
		if share := float64(pixels[c]) / float64(size.Dx()*size.Dy()); share < 0.05 {
			t.Errorf("%.1f%% of the picture has the colour of the %s", 100*share, what)
		}
	}
	// Those are there without any text too, which alone has dozens of shades.
	if len(pixels) < 50 {
		t.Errorf("the picture has only %d colours; are the VMs missing?", len(pixels))
	}
}
