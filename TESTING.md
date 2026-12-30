# Testing

```bash
go vet ./...
go test ./...
```

No test needs `gcloud`, a Google Cloud project or a browser.

## The desktop app

`go test ./cmd/vmup-app` includes a test that starts the app's window, off the screen,
on the pretend cloud and checks the first frame it draws (`TestFirstFrame`). It is
skipped where there is no GPU or, on Linux, no display. On Linux and Windows
`WAILS_FLUIDUI_SOFTWARE=1` draws without a GPU, and `VMUP_NEED_SHOT=1` makes a skip a
failure. Without a screen, as CI runs it on Linux:

```bash
CGO_ENABLED=0 VMUP_NEED_SHOT=1 WAILS_FLUIDUI_SOFTWARE=1 \
  xvfb-run -a go test -tags desktop,purego ./cmd/vmup-app
```

On Linux, plain `go test ./...` leaves the app's own tests out; the tags above
include them.

### The pretend cloud

To click through the app without a Google Cloud project, start it on a pretend one.
This needs what [building the app](README.md#desktop-app) needs. In `cmd/vmup-app`:

```bash
wails3 task fake
```

Its VMs, disks and tunnels are in memory, and vmup's files go to a temporary home
directory that is removed at the end, so your `~/.vmup` is not touched. Each start
begins with the same things:

- VMs `analysis` (running, one of its two tunnels open), `training` and
  `fail-to-start` (both stopped)
- Disks `datasets` (attached to `analysis`) and `scratch` (blank)
- A disk `unmanaged` in project `example-project`, zone `us-central1-a`, to import

Creating, starting, attaching or copying something whose name begins with `fail`
fails. `FAKE` chooses another beginning, as in `wails3 task fake FAKE=many`:

| `FAKE` | |
| --- | --- |
| `slow` | reading the VMs takes a while |
| `empty` | no VMs |
| `many` | more VMs and disks, some with a long name |
| `setup` | not logged in to Google Cloud; a login takes a few seconds |
| `setup-fails` | the same, and the first login fails |
| `install` | neither `gcloud` nor VMs |

A terminal on this computer is real: what you type there is run, in the temporary
home directory, with the prompt `demo$`. One on a VM is only another such shell.

Links to tunnels and terminals outside of the app are only written to the log. The
data directory can only be moved within the temporary home directory.

Closing the window leaves the tray icon; quit the app there. `OFFSCREEN=1` keeps the
window off the screen, without a tray icon or notifications. `THEME=light` or `dark`
sets how it looks, and `VMUP_SIZE=800x560` in the environment its size.

Take screenshots that others will see on the pretend cloud, never with your real VMs.

### Driving it

`wails3 task fake` also serves the window over MCP at <http://127.0.0.1:8765/mcp>, so
that an agent or a script can inspect it, click, type and take pictures of it.
`MCP=127.0.0.1:9000` uses another address. In a development build started without the
Taskfile the environment variable `WAILS_FLUIDUI_MCP=127.0.0.1:8765` does this, and
`VMUP_FAKE_CLOUD=1` the pretend cloud. Production builds have neither.

**`wails3 task mcp` is the real thing:** the same with your real VMs, where creating
costs money and destroying destroys. Leave the address on this computer, since whoever
can reach the port controls your VMs and, through the terminals, your computer. That
goes for the pretend cloud too.

- An operation takes a few seconds, so wait for the text you expect.
- Questions are dialogs in the window. Destroying a VM or deleting a disk needs its
  name typed first.
- The buttons for picking files open the system's own dialogs, which MCP does not
  reach; type the path.

`wails3 task shot OUT=shot.png` draws the first frame to a file and quits. It uses your
real VMs unless `VMUP_FAKE_CLOUD=1` is in the environment.

With the window off the screen you do not see the tray icon, the title bar,
notifications or the question before quitting; look at those by hand.
