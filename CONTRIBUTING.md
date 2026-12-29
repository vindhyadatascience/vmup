# Contributing to vmup

Thanks for your interest in contributing! This document covers how to build,
test, and submit changes.

## Prerequisites

- [Go](https://go.dev/dl/) 1.26 or newer
- [Google Cloud SDK](https://cloud.google.com/sdk/docs/install) (`gcloud`) — required to run the app
- A POSIX shell and `make` (optional, for the `Makefile` targets)

## Building and running

```bash
make build      # build ./vmup for the current platform
make run        # build and run
go vet ./...    # static checks
go test ./...   # tests (when present)
```

You can also build directly with `go build -o vmup .`.

## Project layout

- `main.go` — entry point
- `assets/` — embedded Terraform (`*.tf`) provisioned at runtime
- `internal/core/` — VM lifecycle, data disks, tunnels, file transfer and preflight
  checks, independent of any user interface; front ends call it and render its events
- `internal/tui/` — Bubble Tea TUI screens and components; reaches Google Cloud and
  Terraform only through `internal/core`
- `cmd/vmup-app/` — the desktop app's window, tray icon and React frontend, on Wails;
  see [Desktop app](README.md#desktop-app) for building it
- `cmd/vmup-fluid/` — the same app drawn on the GPU in Go, which is to replace it; its
  design is in [docs/design/desktop.md](docs/design/desktop.md)
- `internal/desktop/` — what the desktop app does, without Wails: background
  operations, state and the tray menu
- `internal/fakecloud/` — a pretend Google Cloud for trying out and testing the
  desktop app; see [TESTING.md](TESTING.md)
- `internal/gcloud/` — gcloud CLI / Compute API integration
- `internal/config/` — settings and `terraform.tfvars` read/write
- `internal/platform/` — environment detection helpers

## Making changes

1. Fork the repository and create a topic branch.
2. Keep changes focused; match the surrounding code style (`gofmt`/tabs for Go).
3. Run `go vet ./...` and `go build ./...` before opening a PR.
4. Write a clear PR description explaining the motivation and the change.

## Commit messages

Use a concise imperative subject line (e.g. "Add data-disk resize support"),
followed by a body explaining the why when the change is non-trivial.

## Reporting bugs and requesting features

Open an issue using the provided templates. For security issues, please follow
[SECURITY.md](SECURITY.md) instead of opening a public issue.

## License

By contributing, you agree that your contributions will be licensed under the
[Apache License 2.0](LICENSE).
