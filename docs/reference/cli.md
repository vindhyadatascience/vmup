# Command Line

Besides the interactive interface that plain `vmup` opens, vmup has commands for scripts
and one-off tasks. They work on the same VMs, disks and tunnels: what one creates, the
other shows.

```bash
vmup vm create analysis --image debian-12 --machine-type e2-standard-4
vmup vm list
vmup transfer up analysis ./data '~/data'
vmup vm stop analysis
```

`vmup --help` lists the commands, and `vmup <command> --help` shows a command's flags
with their defaults. Flags can stand before or after the other arguments.

`vmup update` installs the latest release; see [Update](../getting-started/installation.md#update).

To let an AI assistant drive vmup, see `vmup mcp` in [AI Assistants](../usage/ai-assistants.md).

## Commands

| Command | What it does |
| --- | --- |
| `vmup status` | Show all VMs, tunnels and data disks |
| `vmup doctor` | Check for the gcloud CLI, both Google Cloud logins, and Terraform |
| `vmup vm list` | List VMs with their status, disks and tunnels |
| `vmup vm status NAME` | Show one VM; `--show-password` includes its password |
| `vmup vm create NAME` | Create a VM and open its tunnels **(asks)** |
| `vmup vm start NAME` | Start a VM if it is stopped, and open its tunnels |
| `vmup vm stop NAME` | Close a VM's tunnels and stop it |
| `vmup vm stop --all` | Close all tunnels and stop all VMs, in every project **(asks)** |
| `vmup vm destroy NAME` | Destroy a VM and its boot disk **(asks)** |
| `vmup ssh VM` | Open a shell on a running VM, in this terminal or with `--in TERMINAL` in a new window |
| `vmup tunnel list [VM]` | List open tunnels |
| `vmup tunnel start VM` | Open the tunnels of a running VM; they stay open after the command ends |
| `vmup tunnel stop VM` | Close all tunnels of a VM |
| `vmup disk list` | List data disks |
| `vmup disk create NAME` | Create a data disk **(asks)** |
| `vmup disk import NAME` | Manage an existing Google Cloud disk with vmup |
| `vmup disk resize NAME --size GB` | Grow a data disk **(asks)** |
| `vmup disk attach DISK VM` | Attach a data disk and mount it; with `--format`, erase it first **(asks)** |
| `vmup disk detach DISK VM` | Unmount and detach a data disk; `--all` in place of the VM detaches it everywhere |
| `vmup disk delete NAME` | Delete a data disk and everything on it **(asks)** |
| `vmup transfer up VM LOCAL REMOTE` | Copy a file or directory to a VM |
| `vmup transfer down VM REMOTE LOCAL` | Copy a file or directory from a VM; a directory needs `--recurse` |
| `vmup settings get [KEY]` | Show all settings, or one |
| `vmup settings set KEY VALUE` | Change `data-dir` (**asks** if there are VMs or disks), `image-project`, `terminal` or [`tailscale-secret`](../usage/tailscale.md) |

### Creating a VM

Every setting but the name has a default:

| Flag | Default |
| --- | --- |
| `--project` | gcloud's current project |
| `--zone` | `us-central1-a` |
| `--machine-type` | `e2-highmem-2` |
| `--image` | the first image in your [image project](../usage/settings.md#image-project); required if there is none |
| `--boot-disk-size` | `20` (GB) |
| `--ports` | `8787:8787` |
| `--username`, `--user-domain` | from your gcloud account |

`--image` takes the name of an image, a family such as `debian-12` (which means its newest
image), or `PROJECT/NAME`. The password for services on the VM is generated; see it with
`vmup vm status NAME --show-password`.

If creating a VM fails part-way, run the same command again to finish it, or
`vmup vm destroy NAME` to remove what was created. To change a VM later, edit it in the
interactive interface.

### Opening a shell

`vmup ssh NAME` runs in the terminal you are in. `--in ghostty` opens a new window of
Ghostty instead, and `--in preferred` one of the terminal from the
[settings](../usage/settings.md#terminal). See
[the names of the terminals](../usage/tunnels-and-ssh.md#in-another-terminal).

### Changing the data directory

`vmup settings set data-dir PATH` switches directories and leaves existing VMs and disks
behind; add `--move` to take them along. An empty value (`""`) stands for `~/.vmup`. See
[Settings](../usage/settings.md#data-directory).

## Confirmation

Commands marked **(asks)** cost money or destroy something. On a terminal they say what
they are about to do and wait for a yes. Without one, as in a script or a CI job, they
change nothing and exit with code 3 unless you pass `--yes` (`-y`).

Copying files overwrites what is there without asking.

## Exit codes

| Code | Meaning |
| --- | --- |
| 0 | Success |
| 1 | Error |
| 2 | The command line, or a value in it, is not valid |
| 3 | Confirmation was needed and not given; nothing was changed |
| 4 | Busy: another vmup is changing the same VM or disk |

`vmup ssh` without `--in` is an exception: once the session has begun, it exits with the
code of the remote shell, or 255 if the connection failed.

`vm start`, `vm create` and `tunnel start` exit with 1 if any tunnel could not be opened,
even though the VM is up.

A VM or disk whose status cannot be read is listed as `UNKNOWN` with a warning, and is
not an error. Run `vmup doctor` first if your script depends on being logged in.

## JSON output

With `--json` a command prints a single JSON object to standard output. Progress,
questions and warnings go to standard error, with or without it. `vmup ssh` takes it only
together with `--in`.

```console
$ vmup tunnel list --json
{
  "tunnels": [
    {
      "vm": "analysis",
      "local_port": 8787,
      "remote_port": 8787,
      "pid": 4242,
      "url": "http://localhost:8787"
    }
  ]
}
```

A command that fails prints an `error` object, and a `result` if it got part of the way:

```console
$ vmup vm destroy analysis --json
{
  "error": {
    "kind": "declined",
    "message": "destroy analysis not confirmed; nothing was changed (pass --yes to go ahead without being asked)"
  }
}
```

`kind` is one of:

| Kind | Meaning |
| --- | --- |
| `usage`, `invalid` | The command line, or a value in it, is not valid |
| `declined` | Not confirmed |
| `busy` | Another vmup is changing it; `holder` in the error says which |
| `not_found` | vmup manages no VM or disk of that name |
| `exists` | It already does |
| `attached` | The disk has to be detached first |
| `not_running` | The VM has to be running |
| `not_logged_in` | The message has the login command to run |
| `gcloud_missing` | The gcloud CLI is not installed |
| `ssh` | The VM did not accept SSH connections in time |
| `terraform` | Terraform failed; its output is on standard error |
| `interrupted` | The command was interrupted |
| `error` | Anything else |

New members may be added to the output later, so ignore the ones you do not know.

## Interrupting

++ctrl+c++ stops a command. If Terraform is changing something, vmup first waits for it to
finish that step, so that it can record what it created. Pressing ++ctrl+c++ again kills
Terraform at once, after which vmup may have lost track of some resources.
