# vmup - GCP Instance Manager

A single-binary TUI app for launching and managing GCP compute instances with Terraform, SSH tunneling via IAP, and interactive terminal UI.

## Prerequisites

- [Google Cloud SDK](https://cloud.google.com/sdk/docs/install) (`gcloud` CLI) - Required for IAP SSH tunneling

That's it. Terraform is auto-installed on first run.

## Installation

### macOS / Linux

```bash
curl -fsSL https://raw.githubusercontent.com/vindhyadatascience/vmup/main/install.sh | sh
```

This downloads the latest release binary and installs it to `~/.local/bin`, or to the directory in `VMUP_INSTALL_DIR`. `vmup update` updates it later.

> **macOS note:** release binaries are signed with a Developer ID certificate and notarized by Apple as of v1.10.1, so they run without a Gatekeeper prompt however you obtain them. Because a notarization ticket cannot be attached to a bare binary, Gatekeeper checks it online the first time — if you download a release archive in a browser on a machine with no network, it may still be refused until you reconnect.

### Windows (PowerShell)

```powershell
irm https://raw.githubusercontent.com/vindhyadatascience/vmup/main/install.ps1 | iex
```

This installs the latest release binary to `%LOCALAPPDATA%\vmup` and adds it to your user `PATH`.

### From source

1. Clone this repository:

   ```bash
   git clone https://github.com/vindhyadatascience/vmup.git
   cd vmup
   ```

2. Build and run:

   ```bash
   make run
   ```

   Or build separately:

   ```bash
   make build
   ./vmup
   ```

## Usage

The TUI presents a menu with the following options:

- **Launch New VM** - Configure and provision a new GCP instance. Fill out the form (project ID, VM name, image, machine type, port mappings, etc.), then Terraform runs `init` and `apply` with streaming output. SSH tunnels start automatically after provisioning.

- **Start Tunnels** - Start a stopped VM and re-establish SSH tunnels for the configured port mappings.

- **Stop Tunnels** - Close SSH tunnels and optionally stop the VM to save costs.

- **SSH Session** - Open an interactive SSH session via IAP. The TUI suspends while SSH is active and resumes on exit. It can also open in a new window of Ghostty, iTerm2, WezTerm, kitty or another terminal you have installed.

- **Copy Files** - Transfer files and directories between your machine and a VM over IAP with `gcloud compute scp`, in either direction. For large or repeated transfers, the `transfer-tunnel` command opens an IAP tunnel to the VM's SSH port and prints ready-to-run `scp`, `rsync`, and `sftp` commands, so native tools and VS Code Remote-SSH work too.

- **Destroy VM** - Tear down all resources with `terraform destroy` and clean up the project directory.

### Command line

For scripts and one-off tasks, vmup also has commands:

```bash
vmup status                                    # VMs, tunnels and data disks
vmup vm create analysis --image debian-12      # also: vm list, status, start, stop, destroy
vmup tunnel start analysis                     # also: tunnel list, stop
vmup disk attach reference-data analysis       # also: disk list, create, import, resize, detach, delete
vmup transfer up analysis ./data '~/data'      # also: transfer down
vmup settings get                              # also: settings set
vmup doctor                                    # check prerequisites
```

Every command takes `--json` and `--help`. Commands that cost money or destroy something ask first, and need `--yes` when there is no terminal to ask on. Exit codes: 0 success, 1 error, 2 invalid command line, 3 not confirmed, 4 busy. See the [command line reference](docs/reference/cli.md).

## Desktop app

`cmd/vmup-app` is a desktop app that does everything the TUI does, in a window: create, edit, start, stop and destroy VMs, open their tunnels in the browser, manage data disks, copy files to and from a VM, open terminals on VMs and on your computer, and change the settings. A menu bar (tray) icon shows the running VMs. The app shows what it is about to create or change before it does so. It walks you through installing and logging in to `gcloud`. VMs, disks, settings and tunnels are shared with the terminal programs, so you can switch between them at any time.

There is no download yet. To run it from source you need, besides Go and `gcloud`:

- [Node.js](https://nodejs.org/) 22 or newer
- The Wails CLI, in the version `go.mod` names:

  ```bash
  go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0
  ```

- macOS: the Xcode command line tools (`xcode-select --install`). Linux: a C compiler and the GTK 4 and WebKitGTK 6.0 development packages (`libgtk-4-dev libwebkitgtk-6.0-dev` on Debian and Ubuntu).

Then, in `cmd/vmup-app`:

```bash
wails3 task run        # build and start it
wails3 task dev        # the same, rebuilding on changes
wails3 task package    # macOS: bin/vmup.app, to copy to /Applications
```

Closing the window leaves the app in the menu bar, with its terminals; quit it from there, which closes them. After changing `internal/desktop`, run `wails3 task bindings` and commit the result.

To try the app or test it in a browser, with a pretend Google Cloud if you like, see [TESTING.md](TESTING.md).

On Linux, plain `go build ./...` leaves the app's user interface out, so that it works without GTK. The tasks above add the build tag `desktop`, which includes it.

## Use it from Claude and other AI assistants

`vmup mcp` is an MCP server, so an assistant on your own subscription can manage your VMs. Set one up with:

```bash
vmup mcp install claude-code --write   # or claude-desktop, codex, gemini
```

Without `--write` it prints what to add yourself. Whatever costs money or destroys something returns a dry run first. See [Use vmup from Claude and other AI assistants](docs/usage/ai-assistants.md).

## How It Works

- Project state is stored in `~/.vmup/projects/<vm-name>/` (terraform.tfvars, .terraform/, terraform.tfstate)
- Terraform binary is auto-downloaded to `~/.vmup/bin/` on first run via [hc-install](https://github.com/hashicorp/hc-install)
- The Terraform config (`main.tf`) is embedded in the binary via `go:embed`
- SSH tunnels use `gcloud compute ssh` with IAP tunneling (`--tunnel-through-iap`)
- File transfers use `gcloud compute scp --tunnel-through-iap`; transfer tunnels use `gcloud compute start-iap-tunnel` to reach the VM's SSH port directly

## Building

```bash
make build          # Build for current platform
make build-all      # Cross-compile for darwin/amd64, darwin/arm64, linux/amd64
make clean          # Remove built binaries
```

## Documentation

The documentation site is built with [Material for MkDocs](https://squidfunk.github.io/mkdocs-material/). Building it requires [uv](https://docs.astral.sh/uv/) ([installation instructions](https://docs.astral.sh/uv/getting-started/installation/)) — `uv` runs MkDocs in an ephemeral, cached environment, so no global Python or pip install is needed.

```bash
make docs-serve     # Live-reload preview at http://127.0.0.1:8000
make docs-build     # Build the static site into ./site
make docs-clean     # Remove the built site
```

Deployment is automated: the [Docs workflow](.github/workflows/docs.yml) builds the site and publishes it to GitHub Pages on every push to `main` that touches `docs/`, `overrides/`, or `mkdocs.yml`.

## Releasing

Releases are automated via [GoReleaser](https://goreleaser.com/) and GitHub Actions. To publish a new release, tag the commit and push:

```bash
git tag v1.0.0
git push origin v1.0.0
```

This triggers the Release workflow which cross-compiles binaries for macOS (amd64/arm64), Linux (amd64/arm64), and Windows (amd64), signs and notarizes the macOS binaries, and creates a GitHub Release with the archives and checksums attached.

See [RELEASING.md](RELEASING.md) for the one-time macOS signing/notarization setup (Apple Developer ID certificate and App Store Connect API key).

## After Deployment

Once the instance is created, you can access forwarded services through the SSH tunnels. For images with RStudio, navigate to [localhost:8787](http://localhost:8787/). Your username and password are displayed on the status screen after provisioning. You can change the password with `sudo passwd {userNameHere}`.

### Adding git credentials

Use the GitHub CLI to authenticate with GitHub:

```bash
gh auth login
```

### Authenticating Docker to GitHub Container Registry

Create a classic Personal Access Token (PAT) from GitHub (https://github.com/settings/tokens) with the `read:packages` scope selected, save it to a file called `~/.ghcr_token` and authenticate to the `ghcr.io` registry using the following command:

```bash
cat ~/.ghcr_token | docker login ghcr.io -u <username> --password-stdin
```

## License

vmup is licensed under the [Apache License 2.0](LICENSE). See the [`LICENSE`](LICENSE) and [`NOTICE`](NOTICE) files for details.

Copyright 2026 Vindhya Data Science, Inc.
