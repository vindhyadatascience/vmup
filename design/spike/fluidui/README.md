# FluidUI spike

`cmd/vmup-app` began as this: the desktop app drawn with Wails v3.2.0's FluidUI (Go widgets on
the GPU, no web view): the VM list with live status, Start and Stop behind confirm
dialogs, and in-app terminals (SSH to a VM, or a shell on this computer) on the
existing PTY manager. It uses `internal/desktop` directly, with no bindings layer.

Run it from `cmd/vmup-app`:

    wails3 task run            # THEME=light or THEME=dark to force a theme
    wails3 task mcp            # MCP server on http://127.0.0.1:8765/mcp (MCP=host:port)
    wails3 task fake           # like mcp, on a pretend Google Cloud with invented VMs
    wails3 task shot OUT=x.png # first frame to a PNG, then quit
    wails3 task cross          # CGO_ENABLED=0 builds for macOS, Windows and Linux

The spike has since become the desktop app, `cmd/vmup-app`, and the React app it is
compared with below is gone. The design has moved on too: see
[design/desktop.md](../../desktop.md). What follows is the spike as it was.

## Screenshots

Taken at 1040x700 (2x) on the pretend Google Cloud of [TESTING.md](../../../TESTING.md):
the VMs and the project are invented, and the shell has a temporary home directory and
the prompt `demo$`. This repository is public, so take them only that way:

    wails3 task fake THEME=light OFFSCREEN=1   # then drive it over MCP

The first is `VMUP_FAKE_CLOUD=slow wails3 task shot`, where reading the VMs takes 20 s.

| File | Screen |
| --- | --- |
| 01-loading-light.png | First frame, before the VMs are read |
| 02-vm-list-light.png | VM list and details |
| 03-confirm-start-light.png | Start confirmation |
| 04-terminal-colours-light.png | Local shell: attributes, 16/256/true colour, wide characters, links |
| 05-terminal-vim-light.png | vim with syntax colours |
| 06-terminal-switcher-light.png | Choosing between open terminals |
| 07-vm-list-dark.png | VM list, dark |
| 08-terminal-colours-dark.png | Colours, dark |
| 09-question-close-terminal-dark.png | Closing a terminal that still runs a program |

## Measurements (macOS 27, Apple M5 Pro, Go 1.26)

| | FluidUI | React (web view) |
| --- | --- | --- |
| Production binary, `-s -w`, darwin/arm64 | 34.2 MB | 13.7 MB |
| `CGO_ENABLED=0 -tags purego`, darwin/arm64 | 34.7 MB | n/a |
| Cross-builds, `CGO_ENABLED=0` | darwin/amd64 37.3 MB, windows/amd64 37.9 MB, linux/amd64 36.9 MB | not tried |
| Start to first frame / first `State` call (warm, 5–6 runs) | 177–315 ms | 117–222 ms (815 ms cold) |
| Idle CPU, window shown, 60 s | 0.39 s (0.65%) | 0.24 s (0.4%) over 4 processes |
| Memory (`footprint`) | 275 MB, of which 147 MB GPU and IOSurface | 122 MB over 4 processes |

The terminal gaps and toolkit issues found are in the bead's outcome (vmup-3np.a1sp).
