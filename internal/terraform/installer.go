package terraform

import (
	"context"
	"os"
	"path/filepath"
	"runtime"

	goversion "github.com/hashicorp/go-version"
	"github.com/hashicorp/hc-install/product"
	"github.com/hashicorp/hc-install/releases"

	"github.com/vindhyadatascience/vmup/internal/config"
)

const terraformVersion = "1.12.1"

func BinDir() string {
	return filepath.Join(config.BaseDir(), "bin")
}

// InstalledPath returns the path of vmup's own terraform binary, or "" if it has
// not been installed yet.
func InstalledPath() string {
	name := "terraform"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	p := filepath.Join(BinDir(), name)
	if _, err := os.Stat(p); err != nil {
		return ""
	}
	return p
}

func EnsureInstalled(ctx context.Context) (string, error) {
	if p := InstalledPath(); p != "" {
		return p, nil
	}

	binDir := BinDir()

	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return "", err
	}

	v, err := goversion.NewVersion(terraformVersion)
	if err != nil {
		return "", err
	}

	installer := &releases.ExactVersion{
		Product:    product.Terraform,
		Version:    v,
		InstallDir: binDir,
	}

	return installer.Install(ctx)
}
