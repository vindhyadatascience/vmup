# Testing

```bash
go vet ./...
go test ./...
```

No test needs `gcloud`, a Google Cloud project or a browser.

## The desktop app in a browser

A test build of the desktop app has no window or tray icon and serves the same
user interface over HTTP, so that a person or a browser automation tool can click
through it. It needs what [building the app](README.md#desktop-app) needs. In
`cmd/vmup-app`:

```bash
VMUP_FAKE_CLOUD=1 wails3 task serve    # a pretend Google Cloud: click anything
wails3 task serve                      # your real VMs, as in the app
```

Then open <http://localhost:8791>. `PORT=9000 wails3 task serve` uses another
port. Ctrl-C stops it. Reload the page after a restart.

**Without `VMUP_FAKE_CLOUD` this is the real thing:** creating costs money and
destroying destroys. It listens on localhost only; leave it that way, since
whoever can reach the port controls your VMs and, through the terminals, your
computer. That goes for the pretend cloud too.

### The pretend cloud

Its VMs, disks and tunnels are in memory, and vmup's files go to a temporary home
directory that is removed at the end, so your `~/.vmup` is not touched. Each start
begins with the same things:

- VMs `analysis` (running, one of its two tunnels open), `training` and
  `fail-to-start` (both stopped)
- Disks `datasets` (attached to `analysis`) and `scratch` (blank)
- A disk `unmanaged` in project `example-project`, zone `us-central1-a`, to import

Creating, starting, attaching or copying something whose name begins with `fail`
fails. `VMUP_FAKE_CLOUD=logged-out` begins without the Google Cloud logins, to see
the setup page; logging in there always works.

A terminal on this computer is real: what you type there is run, in the temporary
home directory, with the prompt `demo$`. One on a VM is only another such shell.

Links to tunnels and terminals outside of the app are only written to the log. The data directory
can only be moved within the temporary home directory.

The FluidUI spike has it too: `wails3 task fake` in `cmd/vmup-fluid` opens its
window on the pretend cloud. Take screenshots that others will see on the pretend
cloud, never with your real VMs. `FAKE=slow` keeps it reading the VMs for a while,
`FAKE=empty` has none, `FAKE=many` has more, one with a long name, and `FAKE=setup`
is not logged in; a login takes a few seconds there. With `FAKE=setup-fails` the first
login fails, and `FAKE=install` has neither gcloud nor VMs. `VMUP_SIZE=800x560` in the environment sets the window's size.
Closing that window leaves its tray icon; quit it there. With `OFFSCREEN=1` there is no icon.

`go test ./cmd/vmup-fluid` also starts that window, off the screen, on the pretend
cloud and checks the first frame it draws (`TestFirstFrame`). It is skipped where
there is no GPU or, on Linux, no display. On Linux and Windows
`WAILS_FLUIDUI_SOFTWARE=1` draws without a GPU, and `VMUP_NEED_SHOT=1` makes a skip a
failure. Without a screen, as CI runs it on Linux:

```bash
CGO_ENABLED=0 VMUP_NEED_SHOT=1 WAILS_FLUIDUI_SOFTWARE=1 \
  xvfb-run -a go test -tags desktop,purego ./cmd/vmup-fluid
```

### Driving it

- State comes from the server, so wait for the text you expect rather than for the
  page to load. An operation takes a few seconds.
- Questions are dialogs in the page (`dialog[open]`), not the browser's own, so
  they do not block automation. Destroying a VM or deleting a disk needs its name
  typed first.
- There are no buttons for picking files; type the path.
- Terminals are drawn on a canvas, so their text is not in the page. Have the shell
  write to a file what you want to check, or take a screenshot. They take keys once
  clicked.
- `GET /health` answers once the server is up.

What this cannot show is what only the real app has: the tray icon, the window and
its title bar, native file dialogs, the question before quitting, and a single
running copy.

`go test ./cmd/vmup-app` builds this version and checks over HTTP and WebSocket
that the VMs load and that a stop is asked about and carried out. It does not need
the frontend to be built, and does not test it.
