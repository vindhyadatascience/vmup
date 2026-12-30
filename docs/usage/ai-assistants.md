# Use vmup from Claude and other AI assistants

vmup can be driven by an AI assistant: ask Claude to "start my analysis VM and give me
the RStudio link" and it does. This works through the
[Model Context Protocol](https://modelcontextprotocol.io) (MCP), which most assistants
speak, on the subscription you already have. No API key is needed.

The assistant starts `vmup mcp` on your computer. It uses your own `gcloud` login and
the same VMs, disks and settings as the vmup you run yourself, in the terminal or as the
[desktop app](desktop-app.md), and both can be open at once.

## Set up

First [install vmup](../getting-started/installation.md) and log in as described under
[Prerequisites](../getting-started/prerequisites.md). Then run the command for your
assistant and restart it:

| Assistant | Command |
| --- | --- |
| Claude Desktop | `vmup mcp install claude-desktop --write` |
| Claude Code | `vmup mcp install claude-code --write` |
| Codex CLI | `vmup mcp install codex --write` |
| Gemini CLI | `vmup mcp install gemini --write` |

Other settings in the assistant's configuration are kept, and the previous version of a
file is saved next to it, ending in `.before-vmup`. For Claude Code, vmup runs
`claude mcp add`.

To make the change yourself, leave out `--write` and vmup prints what to add and where.
Any other MCP client works too: have it run `vmup mcp`, and give it a tool timeout of
about 30 minutes if it has such a setting.

## Check that it works

Ask the assistant: *"What is the status of vmup?"* It should list your VMs, or tell you
what is missing.

Then ask it to *"show what destroying VM `<name>` would do, without doing it"*. It should
come back with a dry run, and the VM should still be there.

## What it can do

| Area | Tools |
| --- | --- |
| Overview | `status`, `doctor` |
| VMs | `vm_list`, `vm_status`, `vm_plan`, `vm_create`, `vm_update`, `vm_start`, `vm_stop`, `vm_stop_all`, `vm_destroy` |
| Tunnels | `tunnel_list`, `tunnel_start`, `tunnel_stop` |
| Data disks | `disk_list`, `disk_create`, `disk_import`, `disk_resize`, `disk_attach`, `disk_detach`, `disk_delete` |
| Files | `transfer`, `transfer_tunnel` |
| Choices for a new VM | `zone_list`, `machine_type_list`, `image_list` |

## Safety

- **Dry run first.** Creating, changing or destroying a VM, creating, growing or deleting
  a disk, formatting a disk that has data, and stopping all VMs change nothing at first.
  The assistant gets a description of what would happen, with a rough price where there is
  one, and has to call the tool again with `confirm: true`. It is told to ask you before it
  does.
- **Recreating a VM** takes a second switch, `allow_recreate`, because it loses the boot
  disk. Making the boot disk larger does not recreate the VM; making it smaller does.
- **No dry run** for starting and stopping a single VM, opening and closing tunnels,
  attaching, detaching and importing disks, and copying files. Copying overwrites files
  that are already there.
- **Tools are labelled** as read-only or destructive, so your assistant can ask for
  permission accordingly. The confirmation is a request to the assistant, not a lock:
  keep its permission prompts on for the tools that change things.
- **The VM password** is left out of what the assistant sees, unless you ask it for the
  password.

## Problems

**"not logged in to Google Cloud"**: run the command from the message in a terminal. The
assistant cannot log in for you.

**"gcloud CLI is required but not found in PATH"**: apps started from the desktop do not
see your shell's `PATH`, so the Claude Desktop configuration includes a copy of it. If you
installed or moved `gcloud` since, run `vmup mcp install claude-desktop --write` again from
a terminal where `gcloud` works.

**Gemini CLI shows vmup as disconnected**: it starts servers like vmup only in folders you
trust. Run `gemini trust` in the folder you are working in.

**The assistant gave up waiting**: creating a VM takes several minutes, and some assistants
stop waiting sooner. vmup finishes Terraform runs regardless. Ask for the status a little
later instead of repeating the request.
