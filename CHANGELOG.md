# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Fixed
- Making a VM's boot disk larger keeps the VM. The disk grows in place, and so
  does the filesystem on it if the VM is running; otherwise it should grow when
  the VM next starts. Before, this edit could destroy the VM with everything on
  its boot disk and create it anew, and the terminal interface did not say so.
- The terminal interface lists what an edit changes before you confirm it, and
  asks explicitly if it would destroy and recreate the VM, as making the boot
  disk smaller does.
- Terraform stops with an error if an update would replace a VM and you were not
  asked about that.

### Changed
- The desktop app has a new user interface, which it draws itself on the GPU
  instead of in a web view. Each VM has a page with its tunnels, terminals, files
  and history, a command palette finds every action, and notifications say when
  something is done. It does what it did before. Building it no longer needs
  Node.js, nor GTK's and WebKit's development packages on Linux. As before, there
  is no download yet.

### Removed
- The test build of the desktop app that served it to a browser. A development
  build can instead be driven over MCP, on a pretend Google Cloud; see
  [TESTING.md](TESTING.md).

## [1.10.2] - 2026-12-24

### Fixed
- New VMs install system updates each time they start. The startup script tried
  to, but stopped at a question that nobody could answer. Updates run in the
  background for a few minutes after a start and can restart Docker, which stops
  running containers. Existing VMs keep the script they were made with.

## [1.10.1] - 2026-12-23

### Fixed
- The macOS binaries start. Those of 1.10.0 were notarized, but macOS refused
  to run them because their signature lacked Apple's root certificate. If you
  have 1.10.0 on a Mac, run the install script again; `vmup update` cannot run.

### Changed
- A release is published only after its macOS binaries have started on an Intel
  and an Apple silicon Mac.

## [1.10.0] - 2026-12-23

### Added
- Update checking and a `vmup update` command. vmup checks for a newer release
  in the background at most once a day and shows an unobtrusive badge in the
  title bar when one exists; `u` or the `update` command in the palette explains
  how to install it. `vmup update` downloads the release, verifies it against
  the published checksums, and replaces the binary; `vmup update --check`
  reports without installing. An install owned by a package manager (Homebrew,
  Scoop, winget, Chocolatey, conda) is left to that manager, and an install in a
  directory vmup cannot write to is reported rather than escalated — there is no
  privileged update path. Set `VMUP_NO_UPDATE_CHECK` to disable checking.
- Commands for scripts: `vmup status`, `vm`, `tunnel`, `disk`, `transfer`,
  `settings` and `doctor`. All take `--json` and `--help` and have stable exit
  codes. The ones that cost money or destroy something ask for confirmation, or
  need `--yes` when not run on a terminal. Plain `vmup` still opens the
  interactive interface; an unknown argument is now an error instead of opening
  it too.
- `vmup mcp` lets Claude and other AI assistants drive vmup over the Model
  Context Protocol: list, create, start, stop and destroy VMs, open tunnels,
  manage data disks and copy files. Whatever costs money or destroys something
  returns a dry run first and needs an explicit confirmation.
  `vmup mcp install` prints the setup for Claude Desktop, Claude Code, Codex CLI
  and Gemini CLI, or writes it with `--write`.
- A desktop app, for now only built from source, that does what the interactive
  interface does: create, edit, start, stop and destroy VMs, open tunnels in the
  browser, manage data disks, copy files with a progress bar, and change the
  settings. It has terminals of its own, over SSH on a VM or on this computer. It shows the plan before it creates or changes anything, helps with
  the Google Cloud logins, and has a menu bar (tray) icon for the running VMs.
- New VMs can join your Tailscale network, so that connections to them do not
  end with your Google Cloud login. Off unless
  `vmup settings set tailscale-secret` names a Secret Manager secret.
- Open SSH sessions in the terminal of your choice: Ghostty, iTerm2, Terminal,
  WezTerm, kitty, Alacritty or Warp on macOS; Ghostty, GNOME Terminal, Ptyxis,
  Konsole and others on Linux; Windows Terminal, PowerShell, WezTerm or Alacritty
  on Windows. The desktop app lists them under **Open in Another Terminal**,
  `vmup ssh NAME --in TERMINAL` opens one from the command line, and `C` in the
  interactive interface opens the preferred one, which is a new setting.
  `vmup ssh NAME` opens a shell in the current terminal.
- The desktop app can open a shell through a VM's transfer tunnel, with plain
  `ssh`.
- macOS release binaries are signed with a Developer ID certificate and
  notarized with Apple, removing the Gatekeeper "unidentified developer"
  warning for archives downloaded in a browser.

### Changed
- Several vmup processes can now run side by side. Creating, updating or
  destroying a VM holds a per-VM lock and fails at once, naming the holder, if
  another vmup is already changing that VM. Refreshing the list picks up tunnels
  other vmup processes started.
  Data disks have a lock of their own.
- Creating a data disk under a name vmup already manages, and deleting one that
  is still attached to a VM, are refused before Terraform runs.
- GoReleaser is pinned to `~> v2.18` in the release workflow instead of
  floating on `~> v2`, so released asset names and signing behaviour cannot
  change between releases without an explicit bump.

### Removed
- The outdated `binary_signs` + quill signing recipe in RELEASING.md, which
  referenced a config field that does not exist in GoReleaser OSS.

### Fixed
- Attaching a disk no longer formats it when the check for an existing
  filesystem fails, for example because the connection dropped. The disk stays
  attached and unmounted instead.
- When a disk operation needed a login first, vmup ran it afterwards with the
  settings of the disk selected in the list rather than the ones just entered.

## [1.9.0] - 2026-08-27

### Added
- Copy files to and from a VM over IAP. Press `t` on a running instance (or
  run `copy-files` from the command palette) to open a transfer form: pick a
  direction, a local path, and a remote path. `--recurse` is set automatically
  when the local path is a directory. Runs `gcloud compute scp
  --tunnel-through-iap`, so it uses the same IAP path, IAM grant, and SSH keys
  as the existing SSH and tunnel features — no infrastructure changes needed.
- A `transfer-tunnel` command in the palette opens a raw IAP tunnel to the VM's
  SSH port and shows ready-to-run `scp`, `rsync`, and `sftp` commands for it,
  so native tools and VS Code Remote-SSH can reach the instance. Transfer
  tunnels appear in the instance list and are closed when vmup exits, unlike
  service tunnels, which persist by design.

### Fixed
- The progress log now renders carriage-return output in place instead of
  buffering it, so live progress meters update as they run rather than
  appearing only once the command finishes.

## [1.8.0] - 2026-07-01

### Added
- The Configure New VM form selects regions, zones, and machine types
  dynamically from the Compute API instead of hard-coded lists, and filters
  machine types to the selected image's CPU architecture (ARM64/x86_64).
- A review/confirmation step before a VM is created or updated: it shows a
  summary and requires an explicit yes, so a stray Enter on the last field
  can no longer launch a VM. Backing out (Esc or No) returns to the form with
  everything entered still in place.

### Changed
- Favorited (custom-project) images are now listed alphabetically.
- SSH readiness now always waits with the full timeout and reports the
  underlying gcloud/SSH error when it times out.

### Fixed
- The Region selector shows the default region (us-central1) selected on first
  render instead of scrolling to the top of the list.
- The selected image is now recorded reliably; the picker could previously
  fall back to the default image.
- Images available in both the custom project and the public image list are no
  longer shown twice.

## [1.7.2] - 2026-06-30

### Fixed
- Terraform could fail to install on first run with `unable to verify checksums
  signature: openpgp: key expired`. Upgraded `hc-install` (v0.9.2 → v0.9.5),
  which bundles a current HashiCorp signing key.

## [1.7.1] - 2026-06-30

### Fixed
- The version shown in the app's title bar now matches the release version. It's
  derived from the build version (the same source as `vmup --version`, injected
  from the git tag) instead of a hand-maintained constant, so it can no longer
  drift from the release.

## [1.7.0] - 2026-06-30

First open-source release.

### Added
- Apache-2.0 license, and standard open-source project files (CONTRIBUTING,
  SECURITY, CODE_OF_CONDUCT, issue/PR templates).
- Configurable image source: an optional "image project" setting lists custom
  images above the standard public GCP images when creating a VM, with automatic
  fallback when the configured project isn't accessible.
- Branded documentation site (Material for MkDocs), published to GitHub Pages.
- `vmup --version` flag, with the version stamped into release builds.
- Release artifacts now include a checksums file, and the release pipeline
  supports optional macOS code signing and notarization.

### Changed
- The source image project and the IAP access email domain are no longer
  hard-coded; the username and email domain are derived from the active gcloud
  account.
- The module path is now `github.com/vindhyadatascience/vmup` so the tool can be
  installed with `go install`.
- Install scripts no longer require GitHub authentication.

For releases prior to the open-source release, see the
[GitHub releases](https://github.com/vindhyadatascience/vmup/releases) page
(tags `v1.0.0` through `v1.6.2`).
