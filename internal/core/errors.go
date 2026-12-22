package core

import (
	"fmt"
	"time"
)

// NotInstalledError means the gcloud CLI is missing.
type NotInstalledError struct{}

func (*NotInstalledError) Error() string {
	return "gcloud CLI is required but not found in PATH.\nInstall it from: https://cloud.google.com/sdk/docs/install"
}

// AuthKind is one of the two Google Cloud logins vmup needs.
type AuthKind string

const (
	AuthLogin AuthKind = "login" // the gcloud CLI's own login
	AuthADC   AuthKind = "adc"   // application default credentials, for terraform
)

// AuthError means the user has to log in before the operation can run.
type AuthError struct{ Kind AuthKind }

// Command is the shell command that logs the user in.
func (e *AuthError) Command() string {
	if e.Kind == AuthADC {
		return "gcloud auth application-default login"
	}
	return "gcloud auth login"
}

func (e *AuthError) Error() string {
	return fmt.Sprintf("not logged in to Google Cloud: run '%s'", e.Command())
}

// NotFoundError means vmup does not manage a VM of that name.
type NotFoundError struct{ VM string }

func (e *NotFoundError) Error() string { return fmt.Sprintf("no VM named %q", e.VM) }

// InvalidConfigError means a VM configuration cannot be applied as it is.
type InvalidConfigError struct{ Field, Reason string }

func (e *InvalidConfigError) Error() string { return fmt.Sprintf("invalid %s: %s", e.Field, e.Reason) }

// DeclinedError means Core.Confirm said no, or there was nobody to ask.
type DeclinedError struct {
	Action Action
	VM     string
}

func (e *DeclinedError) Error() string {
	if e.VM == "" {
		return fmt.Sprintf("%s not confirmed; nothing was changed", e.Action)
	}
	return fmt.Sprintf("%s %s not confirmed; nothing was changed", e.Action, e.VM)
}

// Holder says who holds a lock.
type Holder struct {
	PID      int       `json:"pid"`
	FrontEnd string    `json:"front_end"`
	Action   string    `json:"action"`
	Since    time.Time `json:"since"`
}

// BusyError means another operation is changing the same VM.
type BusyError struct {
	Resource string // e.g. "VM my-vm"
	Holder   Holder // zero if the holder could not be read
}

func (e *BusyError) Error() string {
	if e.Holder.PID == 0 {
		return e.Resource + " is busy: another vmup is changing it"
	}
	return fmt.Sprintf("%s is busy: vmup %s (pid %d) has been running %s since %s",
		e.Resource, e.Holder.FrontEnd, e.Holder.PID, e.Holder.Action, e.Holder.Since.Local().Format("15:04:05"))
}

// NotRunningError means the operation needs a running VM.
type NotRunningError struct{ VM, Status string }

func (e *NotRunningError) Error() string {
	return fmt.Sprintf("VM %s is not running (status: %s)", e.VM, e.Status)
}

// SSHError means a running VM did not accept SSH connections in time.
type SSHError struct {
	VM  string
	Err error
}

func (e *SSHError) Error() string { return fmt.Sprintf("SSH not available: %v", e.Err) }
func (e *SSHError) Unwrap() error { return e.Err }

// TerraformError means a terraform step failed. Its output went to Events.
type TerraformError struct {
	Step string // "init", "apply" or "destroy"
	Err  error
}

func (e *TerraformError) Error() string { return fmt.Sprintf("terraform %s: %v", e.Step, e.Err) }
func (e *TerraformError) Unwrap() error { return e.Err }
