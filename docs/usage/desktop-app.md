# Desktop App

vmup also comes as a desktop app for macOS, Windows, and Linux. It does everything the
terminal interface does, in a window: create VMs, open their tunnels, manage data disks,
copy files, and work in terminals.

It is another way in, not another vmup. The app, the terminal interface, the
[command line](../reference/cli.md) and [AI assistants](ai-assistants.md) share the same
VMs, disks, settings, and tunnels, so you can switch between them at any time.

See [Installation](../getting-started/installation.md#desktop-app) for how to get it.

![The overview of a running VM with its tunnels, sign-in details, data disks and machine](../assets/app/overview-light.png#only-light){ .vmup-shot }
![The overview of a running VM with its tunnels, sign-in details, data disks and machine](../assets/app/overview-dark.png#only-dark){ .vmup-shot }

## Connecting to Google Cloud

If something is missing when the app starts, it walks you through three steps:

1. **Install the gcloud command line**: opens Google's instructions, and checks again
   when you are done.
2. **Log in to Google Cloud**: to list, start, and stop VMs and to open tunnels.
3. **Let Terraform use your account**: a second login, which Terraform needs to create
   and change VMs.

Both logins continue in your browser. If it did not open, **Copy link** gives you the
address. When a login runs out later, a bar at the top of the window says so and has the
button to log in again.

![The three setup steps, with the first one done](../assets/app/setup-light.png#only-light){ .vmup-shot }
![The three setup steps, with the first one done](../assets/app/setup-dark.png#only-dark){ .vmup-shot }

## VMs

The sidebar lists your VMs, running ones first, with their status and open tunnels. Click
one to see its page:

- **Overview**: tunnels, the username and password for services such as RStudio, the SSH
  command, data disks, and the machine itself
- **Files**: copy files to and from the VM
- **Activity**: what vmup did to this VM, with the logs
- A tab for each terminal you open on it

**Start** or **Stop…** is at the top right. The **⋯** menu beside it has the rest: edit,
attach or detach a disk, open another terminal program, and destroy. **Stop all VMs…** is
in the **⋯** menu above the list.

While something runs, a bar shows the latest line of its log, with **Show log** and
**Cancel**. If it fails, the bar says why and offers to try again where that makes sense.
**Activity** in the sidebar has the logs of all VMs and disks since the app was started.

### Creating and editing

Click **+** above the list to create a VM, or **Edit…** on its page to change one. The
fields are those of the [launch form](../getting-started/first-vm.md#2-create-a-new-instance).
Each port can also have a label, such as "RStudio", which the app then shows with the
tunnel.

Nothing happens until you have seen the plan. **Review…** lists what will be created, or
what will change, with the estimated price per hour:

![The review of a new VM: type, disk, image, zone, project, ports, access and price](../assets/app/review-light.png#only-light){ .vmup-shot }
![The review of a new VM: type, disk, image, zone, project, ports, access and price](../assets/app/review-dark.png#only-dark){ .vmup-shot }

A larger boot disk grows in place. A smaller one means destroying the VM and creating it
anew, so the review warns you and the button turns red:

![The review of a smaller boot disk, warning that everything on it may be lost](../assets/app/edit-shrink-light.png#only-light){ .vmup-shot }
![The review of a smaller boot disk, warning that everything on it may be lost](../assets/app/edit-shrink-dark.png#only-dark){ .vmup-shot }

### Destroying

**⋯ → Destroy…** asks you to type the VM's name. It deletes the VM with its network and
its boot disk. [Data disks](data-disks.md) are kept.

## Tunnels

Each port of a VM is a row under **Tunnels**. **Open** and **Close** work on one tunnel,
**Open all** and **Close all** on all of them. **Browse** opens what is behind an open
tunnel, such as RStudio, in your browser.

Tunnels stay open when you quit the app. See [Tunnels & SSH](tunnels-and-ssh.md) for how
they work.

## Terminals

**Open terminal** on a running VM's page starts an SSH session in a tab. Open as many as
you like, and show two side by side. **This computer** in the sidebar opens a shell on
your own machine.

![Two terminals on a VM side by side](../assets/app/terminal-light.png#only-light){ .vmup-shot }
![Two terminals on a VM side by side](../assets/app/terminal-dark.png#only-dark){ .vmup-shot }

The buttons at the right search the output, show two terminals, and hide everything but
the terminal. If a connection ends, **Reconnect** opens it again.

If you prefer your own terminal program, choose **⋯ → Open in another terminal**. It lists
the [supported ones](tunnels-and-ssh.md#in-another-terminal) you have installed.

## Files

The **Files** tab uploads and downloads files and folders. Type a path, pick it, or drop a
file or folder on the page. Files of the same name are overwritten.

![Uploading a folder to a VM](../assets/app/files-light.png#only-light){ .vmup-shot }
![Uploading a folder to a VM](../assets/app/files-dark.png#only-dark){ .vmup-shot }

Under **Use your own tools**, **Open tunnel** opens a
[transfer tunnel](tunnels-and-ssh.md#using-scp-rsync-and-sftp-directly) and shows the
`scp`, `rsync`, and `sftp` commands to copy.

## Data disks

**Data disks** in the sidebar lists your [persistent disks](data-disks.md) and where they
are attached. **New disk…** and **Import…** add one, **Attach…** and **Detach…** move it
between VMs, and the **⋯** menu makes it larger or deletes it. Creating and enlarging show
the estimated price per month first. Deleting asks for the disk's name, and works only
while the disk is detached.

![The list of data disks](../assets/app/disks-light.png#only-light){ .vmup-shot }
![The list of data disks](../assets/app/disks-dark.png#only-dark){ .vmup-shot }

## Command palette and keys

Press ++cmd+k++ on macOS, or ++ctrl+shift+k++ on Windows and Linux, to search VMs and run
any command. Those for the VM you are looking at come first.

![The command palette](../assets/app/palette-light.png#only-light){ .vmup-shot }
![The command palette](../assets/app/palette-dark.png#only-dark){ .vmup-shot }

| Action | macOS | Windows and Linux |
| --- | --- | --- |
| Search or run a command | ++cmd+k++ | ++ctrl+shift+k++ |
| New VM | ++cmd+n++ | ++ctrl+shift+n++ |
| New terminal | ++cmd+t++ | ++ctrl+shift+t++ |
| Close the terminal | ++cmd+w++ | ++ctrl+shift+w++ |
| Find in the terminal | ++cmd+f++ | ++ctrl+shift+f++ |
| Previous / next tab | ++shift+cmd+bracket-left++ / ++shift+cmd+bracket-right++ | ++ctrl+shift+alt+bracket-left++ / ++ctrl+shift+alt+bracket-right++ |
| Go to a VM, in the order of the list | ++cmd+1++ to ++cmd+9++ | ++ctrl+shift+1++ to ++ctrl+shift+9++ |
| Only the terminal | ++shift+cmd+f++ | ++ctrl+shift+alt+f++ |
| Refresh | ++cmd+r++ | ++ctrl+shift+r++ |
| Settings | ++cmd+comma++ | ++ctrl+shift+comma++ |
| Show this list | ++cmd+slash++ | ++ctrl+shift+slash++ |

The single-key shortcuts of the [terminal interface](command-palette-and-keys.md) do not
apply here.

## Menu bar icon

The app keeps an icon in the menu bar, or in the notification area on Windows and Linux.
It is filled while a VM is running. Its menu shows each VM, and starts and stops VMs, opens
and closes their tunnels, and opens what is behind them in the browser.

Closing the window leaves the app running there, with its terminals. **Quit vmup** in the
menu ends it, and asks first if a terminal is open or something is still running.

On Linux the icon needs a D-Bus session bus, which containers, SSH sessions and some small
window managers do not have. There the app has no icon, and closing the window quits it.

When a longer operation finishes, or any fails, while you are not looking at the window,
you get a notification.

## Settings

**Settings** has the same [settings](settings.md) as the terminal interface, and one of its
own: **Theme** is light, dark, or the same as the computer.
