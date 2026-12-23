package core

import (
	"context"
	"fmt"
	"os/exec"

	"github.com/vindhyadatascience/vmup/internal/gcloud"
)

// PreflightReport says which prerequisites are in place.
type PreflightReport struct {
	GCloudInstalled bool
	LoggedIn        bool   // gcloud auth login
	ADC             bool   // gcloud auth application-default login
	TerraformPath   string // empty until terraform is installed, which vmup does on first use
}

// Err returns the first problem only the user can fix, or nil. A missing
// terraform is not one: operations that need it install it.
func (r PreflightReport) Err() error {
	switch {
	case !r.GCloudInstalled:
		return &NotInstalledError{}
	case !r.LoggedIn:
		return &AuthError{Kind: AuthLogin}
	case !r.ADC:
		return &AuthError{Kind: AuthADC}
	}
	return nil
}

// Preflight checks every prerequisite without changing anything.
func (c *Core) Preflight(ctx context.Context) (PreflightReport, error) {
	r := PreflightReport{
		GCloudInstalled: c.GCloud.Installed(),
		TerraformPath:   c.Terraform.InstalledPath(),
	}
	if r.GCloudInstalled {
		r.LoggedIn = c.GCloud.HasAuth(ctx)
		r.ADC = c.GCloud.HasADC(ctx)
	}
	return r, ctx.Err()
}

// CheckGCloud returns *NotInstalledError if the gcloud CLI is missing.
func (c *Core) CheckGCloud() error {
	if !c.GCloud.Installed() {
		return &NotInstalledError{}
	}
	return nil
}

// InstallTerraform installs terraform if needed and returns its path.
func (c *Core) InstallTerraform(ctx context.Context) (string, error) {
	path, err := c.Terraform.EnsureInstalled(ctx)
	if err != nil {
		return "", fmt.Errorf("install terraform: %w", err)
	}
	return path, nil
}

// checkAuth verifies both logins terraform operations need.
func (c *Core) checkAuth(ctx context.Context, say func(string)) error {
	say("Checking GCP authentication...")
	if err := c.checkLogin(ctx); err != nil {
		return err
	}
	ok := c.GCloud.HasADC(ctx)
	if err := ctx.Err(); err != nil {
		return err
	}
	if !ok {
		return &AuthError{Kind: AuthADC}
	}
	say("GCP authentication verified.")
	return nil
}

// checkLogin verifies the login that operations on gcloud alone need.
func (c *Core) checkLogin(ctx context.Context) error {
	ok := c.GCloud.HasAuth(ctx)
	if err := ctx.Err(); err != nil {
		return err
	}
	if !ok {
		return &AuthError{Kind: AuthLogin}
	}
	return nil
}

// LoginCommand returns the command that logs the user in. It is interactive:
// give it the terminal, or let it open a browser.
func LoginCommand(kind AuthKind) *exec.Cmd {
	if kind == AuthADC {
		return gcloud.ADCLoginCommand()
	}
	return gcloud.AuthLoginCommand()
}
