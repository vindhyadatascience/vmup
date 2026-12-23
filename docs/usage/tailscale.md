# Tailscale

vmup's own tunnels need a current Google Cloud login. If your organization ends logins
after some hours, tunnels end with them, in the middle of long work too. With
[Tailscale](https://tailscale.com), new VMs also join your private network (tailnet), and
you connect to them with plain `ssh` from any of your devices. The tunnels through
Google's IAP stay, as a second way in.

It is off by default. An administrator sets up the first two parts once.

## 1. In Tailscale

In the [access rules](https://login.tailscale.com/admin/acls), add a tag for these VMs and
say who may reach them:

```json
"tagOwners": {"tag:vmup": ["autogroup:admin"]},
"grants": [
  {"src": ["autogroup:member"], "dst": ["tag:vmup"], "ip": ["tcp:22"]}
]
```

Do not give `tag:vmup` access to anything, as `src`. **Look for a rule with `"src": ["*"]`**,
which a new tailnet has: it lets the VMs reach all your devices. Change its `src` to
`["autogroup:member"]`, which means your people's own devices.

Then create an OAuth client with the scope **Auth Keys** (write) and the tag `tag:vmup`,
and keep its secret, which starts with `tskey-client-`, for the next step. An ordinary
auth key for that tag works too, but expires after 90 days at most.

## 2. In Google Cloud

Store it in Secret Manager. This asks for the secret without showing it or leaving it in
your shell's history:

```bash
gcloud services enable secretmanager.googleapis.com iam.googleapis.com --project=PROJECT
```

```bash
gcloud secrets create tailscale --project=PROJECT
```

```bash
read -rs KEY; [ -n "$KEY" ] && printf %s "$KEY" | gcloud secrets versions add tailscale --data-file=- --project=PROJECT; unset KEY
```

The second command waits, without showing anything, for you to paste the secret and press
Enter. It should answer `Created version [1]`; if it says nothing, the paste was empty, so
run it again. You need not keep the secret anywhere else: if it is ever lost, make a new
one, as [below](#replacing-the-secret).

Whoever creates VMs needs the right to create service accounts in the VM's project
(`roles/iam.serviceAccountAdmin`), to use them (`roles/iam.serviceAccountUser`), and to
grant access to this secret (`roles/secretmanager.admin` on the secret).

## 3. In vmup

```bash
vmup settings set tailscale-secret projects/PROJECT/secrets/tailscale
```

This applies to VMs you create afterwards, in every vmup interface. An empty value turns it
off again. Existing VMs stay as they are.

## Connecting

Connect once with vmup, which puts your SSH key on the VM. After that, on a device in your
tailnet:

```bash
ssh -i ~/.ssh/google_compute_engine USERNAME@VM-NAME
```

This needs no Google Cloud login, unless your organization uses
[OS Login](https://cloud.google.com/compute/docs/oslogin) or your key has an expiry date.

If the name is not found, use the address that `tailscale status` shows. On a Mac with
Tailscale from Homebrew or MacPorts, macOS does not look names up in the tailnet.

## Checking a VM

`tailscale status` on your device should list the VM a minute or two after it was created.
To see that the VM cannot reach your devices, try one from the VM, with a device that has
SSH or another service on. This should time out:

```bash
nc -zvw 3 DEVICE-ADDRESS 22
```

## Replacing the secret

Create a new OAuth client in Tailscale, and store its secret with the `versions add` command
above. VMs use the newest version the next time they start. Then revoke the old client in
Tailscale. VMs that are already connected stay connected.

## Good to know

- A VM leaves the tailnet by itself some time after it is stopped or destroyed, and joins
  again when it starts. Its Tailscale address may change then; its name stays.
- VMs join without waiting for approval, even if your tailnet asks for that for other
  devices.
- Anyone who can use a shell on the VM can read the secret, and with it add more machines
  tagged `tag:vmup`. That is why the tag should not have access to anything. Containers are
  kept from the VM's service account, except those that use the host's network.
- Connections are usually direct. Where a firewall prevents that, Tailscale relays the
  traffic, which is slower. `tailscale status` shows which it is.
- If a VM does not show up in the tailnet, look for `tailscale` in its log:
  `sudo journalctl -u google-startup-scripts`.
