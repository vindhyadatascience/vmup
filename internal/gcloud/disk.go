package gcloud

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/vindhyadatascience/vmup/internal/config"
)

// ErrDiskNotFound means a project has no disk of that name in that zone.
var ErrDiskNotFound = errors.New("disk not found")

// FetchDisk returns the current state of one disk.
func FetchDisk(ctx context.Context, cfg config.DiskConfig) (DiskInfo, error) {
	body, err := apiGetContext(ctx, fmt.Sprintf("https://compute.googleapis.com/compute/v1/projects/%s/zones/%s/disks/%s",
		url.PathEscape(cfg.ProjectID), url.PathEscape(cfg.Zone), url.PathEscape(cfg.Name)))
	if err != nil {
		if strings.Contains(err.Error(), "API error 404") {
			return DiskInfo{}, fmt.Errorf("%w: %v", ErrDiskNotFound, err)
		}
		return DiskInfo{}, err
	}
	var d diskResource
	if err := json.Unmarshal(body, &d); err != nil {
		return DiskInfo{}, fmt.Errorf("parsing disk response: %w", err)
	}
	return d.info(), nil
}

// AttachDisk attaches a persistent disk to an instance.
// mode should be "rw" or "ro".
func AttachDisk(ctx context.Context, vm config.Config, diskName, mode string) error {
	cmd := command(ctx, "compute", "instances", "attach-disk",
		vm.VMName,
		"--project", vm.ProjectID,
		"--zone", vm.Zone,
		"--disk", diskName,
		"--device-name", diskName,
		"--mode", mode,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("attach disk: %s: %w", strings.TrimSpace(string(out)), err)
	}
	return nil
}

// DetachDisk detaches a persistent disk from an instance.
func DetachDisk(ctx context.Context, vm config.Config, diskName string) error {
	cmd := command(ctx, "compute", "instances", "detach-disk",
		vm.VMName,
		"--project", vm.ProjectID,
		"--zone", vm.Zone,
		"--disk", diskName,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("detach disk: %s: %w", strings.TrimSpace(string(out)), err)
	}
	return nil
}

// --- Remote mount operations (run on VM via SSH) ---

// FindDiskDevice resolves a disk name to its device path on the VM.
// It polls for up to 30 seconds since the device may take a moment to appear
// after GCP reports the disk as attached.
func FindDiskDevice(ctx context.Context, vmCfg config.Config, diskName string, onRetry func(attempt int)) (string, error) {
	symlink := fmt.Sprintf("/dev/disk/by-id/google-%s", diskName)
	cmd := fmt.Sprintf("readlink -f %s", symlink)

	for attempt := 1; attempt <= 10; attempt++ {
		out, err := RunSSHCommand(ctx, vmCfg, cmd)
		if err == nil && out != "" && strings.HasPrefix(out, "/dev/") && out != symlink {
			return out, nil
		}

		if attempt == 10 {
			// On final failure, list available devices for diagnostics
			listing, _ := RunSSHCommand(ctx, vmCfg, "ls -1 /dev/disk/by-id/google-* 2>/dev/null || echo '(none)'")
			return "", fmt.Errorf("could not resolve device for disk '%s' after %d attempts. Available devices:\n%s", diskName, attempt, listing)
		}

		if onRetry != nil {
			onRetry(attempt)
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
	return "", fmt.Errorf("could not resolve device for disk '%s'", diskName)
}

// FilesystemType returns the type of the filesystem on the device as mount and
// /etc/fstab take it, or "" for a blank device. Callers format the device if it
// is blank, so anything short of a clear answer is an error. blkid exits with 2
// both for a blank device and for one it cannot read, hence the read before it.
func FilesystemType(ctx context.Context, vmCfg config.Config, device string) (string, error) {
	out, err := RunSSHCommand(ctx, vmCfg, fmt.Sprintf(
		"sudo head -c 4096 %s > /dev/null && { sudo blkid %s; echo blkid-exit=$?; }", device, device))
	if err != nil {
		return "", fmt.Errorf("check filesystem: %w", err)
	}
	return parseBlkid(out)
}

// The space keeps out PTTYPE and SEC_TYPE. The type goes into a root command.
var blkidType = regexp.MustCompile(` TYPE="([A-Za-z0-9_.-]+)"`)

func parseBlkid(out string) (string, error) {
	switch {
	case strings.HasSuffix(out, "blkid-exit=0"):
		if m := blkidType.FindStringSubmatch(out); m != nil {
			return m[1], nil
		}
		// Something else is on it, such as a partition table: not blank.
		return "auto", nil
	case out == "blkid-exit=2": // nothing recognised on the device
		return "", nil
	}
	return "", fmt.Errorf("check filesystem: unexpected answer from blkid: %q", out)
}

// FormatDisk formats a device with the given filesystem type.
func FormatDisk(ctx context.Context, vmCfg config.Config, device, fsType string) error {
	var cmd string
	switch fsType {
	case "xfs":
		cmd = fmt.Sprintf("sudo mkfs.xfs -f %s", device)
	default:
		cmd = fmt.Sprintf("sudo mkfs.ext4 -m 0 -E lazy_itable_init=0,lazy_journal_init=0,discard %s", device)
	}
	_, err := RunSSHCommand(ctx, vmCfg, cmd)
	if err != nil {
		return fmt.Errorf("format disk: %w", err)
	}
	return nil
}

// MountDisk creates the mount point and mounts the device.
// mode should be "rw" or "ro".
func MountDisk(ctx context.Context, vmCfg config.Config, device, mountPoint, mode string) error {
	opts := "discard,defaults"
	if mode == "ro" {
		opts = "ro,discard"
	}
	cmd := fmt.Sprintf("sudo mkdir -p %s && sudo mount -o %s %s %s", mountPoint, opts, device, mountPoint)
	_, err := RunSSHCommand(ctx, vmCfg, cmd)
	if err != nil {
		return fmt.Errorf("mount disk: %w", err)
	}
	return nil
}

// ConfigureFstab adds the disk to /etc/fstab for persistence across reboots.
// Uses UUID and nofail to prevent boot failures if the disk is detached.
// mode should be "rw" or "ro".
func ConfigureFstab(ctx context.Context, vmCfg config.Config, device, mountPoint, fsType, mode string) error {
	// Get UUID
	uuidCmd := fmt.Sprintf("sudo blkid -s UUID -o value %s", device)
	uuid, err := RunSSHCommand(ctx, vmCfg, uuidCmd)
	if err != nil {
		return fmt.Errorf("get UUID: %w", err)
	}
	if uuid == "" {
		return fmt.Errorf("could not determine UUID for %s", device)
	}

	mountOpts := "discard,nofail"
	if mode == "ro" {
		mountOpts = "ro,discard,nofail"
	}

	// Remove any existing entry for this UUID (mode may have changed)
	removeCmd := fmt.Sprintf("sudo sed -i '/UUID=%s/d' /etc/fstab", uuid)
	_, _ = RunSSHCommand(ctx, vmCfg, removeCmd)

	// Append new entry
	entry := fmt.Sprintf("UUID=%s %s %s %s 0 2", uuid, mountPoint, fsType, mountOpts)
	appendCmd := fmt.Sprintf("echo '%s' | sudo tee -a /etc/fstab > /dev/null", entry)
	_, err = RunSSHCommand(ctx, vmCfg, appendCmd)
	if err != nil {
		return fmt.Errorf("update fstab: %w", err)
	}
	return nil
}

// UnmountDisk unmounts a device if it is currently mounted and removes its fstab entry.
func UnmountDisk(ctx context.Context, vmCfg config.Config, device string) error {
	// Unmount if currently mounted (ignore error if not mounted)
	unmountCmd := fmt.Sprintf("sudo umount %s 2>/dev/null; true", device)
	_, _ = RunSSHCommand(ctx, vmCfg, unmountCmd)

	// Remove fstab entry by UUID
	uuidCmd := fmt.Sprintf("sudo blkid -s UUID -o value %s 2>/dev/null", device)
	uuid, _ := RunSSHCommand(ctx, vmCfg, uuidCmd)
	if uuid != "" {
		removeCmd := fmt.Sprintf("sudo sed -i '/UUID=%s/d' /etc/fstab", uuid)
		_, _ = RunSSHCommand(ctx, vmCfg, removeCmd)
	}

	return nil
}

// SetMountOwnership sets the owner and permissions on the mount point.
func SetMountOwnership(ctx context.Context, vmCfg config.Config, mountPoint, owner string) error {
	cmd := fmt.Sprintf("sudo chown -R %s:%s %s && sudo chmod 755 %s", owner, owner, mountPoint, mountPoint)
	_, err := RunSSHCommand(ctx, vmCfg, cmd)
	if err != nil {
		return fmt.Errorf("set ownership: %w", err)
	}
	return nil
}
