# Installation

vmup ships as a single static binary for macOS, Linux, and Windows. The install scripts
download the latest release, verify your platform, and put the binary on your `PATH`.

=== "macOS / Linux"

    ```bash
    curl -fsSL https://raw.githubusercontent.com/vindhyadatascience/vmup/main/install.sh | sh
    ```

    The script detects your OS and architecture (Intel or Apple Silicon / arm64) and
    installs to `~/.local/bin`, where vmup can later update itself, and says so when that
    is not on your `PATH`. Only if it cannot write there does it use `/usr/local/bin`.

    To choose the directory, set `VMUP_INSTALL_DIR`:

    ```bash
    curl -fsSL https://raw.githubusercontent.com/vindhyadatascience/vmup/main/install.sh | VMUP_INSTALL_DIR="$HOME/bin" sh
    ```

    !!! note "macOS Gatekeeper"
        As of v1.10.1, release binaries are signed with a Developer ID certificate and
        notarized by Apple, so they run without a Gatekeeper prompt no matter how you
        install them. A notarization ticket cannot be stapled to a bare binary, so
        Gatekeeper verifies it online the first time a browser-downloaded copy runs —
        on a machine with no network that check can still fail until you reconnect.

        On **v1.9.0 and earlier** the binaries are unsigned. Installing via the script
        is unaffected (`curl` does not set the quarantine flag), but a release archive
        downloaded in a browser is flagged as from an unidentified developer; clear it
        with `xattr -d com.apple.quarantine ./vmup`.

=== "Windows (PowerShell)"

    ```powershell
    irm https://raw.githubusercontent.com/vindhyadatascience/vmup/main/install.ps1 | iex
    ```

    The script installs to `%LOCALAPPDATA%\vmup` and adds that directory to your user
    `PATH`. **Open a new terminal** afterwards for the `PATH` change to take effect.

## Verify the install

```bash
vmup
```

You should see the vmup menu. Press ++q++ to quit.

## Update

```bash
vmup update
```

This downloads the latest release, checks it against the published checksums and replaces
the binary. `vmup update --check` only reports whether there is one. The interactive
interface looks for a new release once a day and shows it in the title bar; press ++u++
for what to do. Set `VMUP_NO_UPDATE_CHECK` to any value to turn that off.

vmup does not replace itself in a directory you cannot write to, such as `/usr/local/bin`,
or when a package manager installed it. It says what to run instead. If you move from
`/usr/local/bin` to `~/.local/bin`, remove the old copy, or your shell may keep finding it.

## Manual download

Release archives are attached to each
[GitHub release](https://github.com/vindhyadatascience/vmup/releases)
and named `vmup_<os>_<arch>.tar.gz`:

| Platform | Archive |
| --- | --- |
| macOS (Apple Silicon) | `vmup_darwin_arm64.tar.gz` |
| macOS (Intel) | `vmup_darwin_amd64.tar.gz` |
| Linux (x86_64) | `vmup_linux_amd64.tar.gz` |
| Linux (arm64) | `vmup_linux_arm64.tar.gz` |
| Windows (x86_64) | `vmup_windows_amd64.tar.gz` |

Extract the archive and place the `vmup` binary anywhere on your `PATH`.

## Desktop app

The [desktop app](../usage/desktop-app.md) is not part of the releases yet. Signed
downloads will come with a later release. Until then you can build it from source. You need:

- [Go](https://go.dev/dl/) and the [`gcloud` CLI](prerequisites.md)
- The Wails CLI:

    ```bash
    go install github.com/wailsapp/wails/v3/cmd/wails3@v3.2.0
    ```

- On macOS, the Xcode command line tools (`xcode-select --install`). On Linux, GTK 4 and
  OpenGL (`libgtk-4-1 libegl1 libgl1` on Debian and Ubuntu).

Then build and start it:

```bash
git clone https://github.com/vindhyadatascience/vmup.git
cd vmup/cmd/vmup-app
wails3 task run
```

On macOS, `wails3 task package` makes `bin/vmup.app`, which you can copy to
`/Applications`.

## From source

Requires [Go](https://go.dev/dl/):

```bash
git clone https://github.com/vindhyadatascience/vmup.git
cd vmup
make build
./vmup
```

Or `make run` to build and launch in one step.

Next: [launch your first VM](first-vm.md).
