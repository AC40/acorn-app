# Run your own Acorn server

Acorn has two parts: a server that runs your bots day and night, and the apps for Mac and iPhone. This page is about the server. One command installs it.

## What you need

A computer that stays on:

- a Mac with macOS 14 or newer, for example a Mac mini, or
- a Linux machine (Ubuntu, Debian, Fedora, Arch) with 1 GB of free memory and 5 GB of disk space, at home or rented.

You also need a brain for your bots: a subscription such as Claude or ChatGPT, or an API key of a model provider. You add it in the app.

## Install

### At home, or on a machine you already use

Run this as your normal user:

```bash
curl -fsSL https://github.com/AC40/acorn-app/releases/latest/download/install.sh | bash
```

It installs what is missing (Node.js, uv, and bubblewrap on Linux), starts Acorn as a service, and shows an address, a 6-digit code and a QR code.

Your phone reaches this address only in your home network. For everywhere else, install [Tailscale](https://tailscale.com) on the server and on your devices. It is free for personal use, and nothing is open to the internet. Run the command again after that: Acorn then shows the Tailscale address.

### On a rented server

Any provider works. A small machine is enough: 2 processors and 4 GB of memory serve a handful of bots. Choose Ubuntu 24.04 or newer, and run the command as root:

```bash
curl -fsSL https://github.com/AC40/acorn-app/releases/latest/download/install.sh | sudo bash
```

Acorn then runs as a user of its own, with https and a certificate from Let's Encrypt. Without a domain it uses a free name made from the address of the machine, such as `203-0-113-7.sslip.io`. With a domain of your own, point it to the machine first and run:

```bash
curl -fsSL https://github.com/AC40/acorn-app/releases/latest/download/install.sh | sudo ACORN_DOMAIN=acorn.example.com bash
```

Many providers have a firewall in their web console. It must let in the ports 80 and 443 (TCP), and for calls 7881 (TCP) and 7882 (UDP).

You can also skip the terminal: paste [cloud-init.yaml](../deploy/cloud-init.yaml) as "user data" when you make the machine.

## Connect the apps

Install the [Mac app](MAC.md) and the [iPhone app](IPHONE.md). Then use one of these:

| On the server | In the app |
|---|---|
| `acorn pair` | Scan the QR code, or type the address and the code. It works for 10 minutes. |
| `acorn pair --link 72h` | Open the link on the device. It works once, within 72 hours. Send it only over a private channel: who opens it first is connected. |

On a rented server, put `sudo` in front. Each device can be removed in **Settings › Server & Devices**.

## Look after it

| Command | What it does |
|---|---|
| `acorn update` | Installs the newest version. It makes a backup first. When the new version does not start, the old one comes back. |
| `acorn backup` | Writes one file with everything: chats, files, settings, and the key to your secrets. Keep it private. |
| `acorn restore <file>` | Goes back to a backup, also on a new machine. |
| `acorn doctor` | Checks the machine and says what is wrong. |
| `acorn where` | Shows the address and the data folder. |
| `acorn meetings setup` | Sets up the program with which a bot joins your calls. It needs Docker, an Intel or AMD processor, 5 GB of disk space and 2 to 4 GB of memory for each call at the same time. |

On a rented server, put `sudo` in front of each of them.

To update every night, run the install command again with `ACORN_AUTO_UPDATE=1` before `bash` (Linux only).

Backups run by themselves when you turn them on in **Settings › Backup & Storage**. A backup on the same disk does not help when the disk breaks, so copy one to another place now and then.

The log is in `journalctl --user -u acorn -f` (Linux), `journalctl -u acorn -f` (Linux, installed as root) or `~/.acorn/logs/acorn.log` (Mac).

## Settings of the installer

Put them before `bash`, and after `sudo` if you use it. Run the installer again to change one. The others stay.

| Setting | Meaning |
|---|---|
| `ACORN_NAME="Home"` | Name of the server in the apps |
| `ACORN_DOMAIN=…` | https for this name. `auto` makes a name from the address, `off` turns it off |
| `ACORN_PORT=7777` | Another port, without a domain |
| `ACORN_PUBLIC_URL=https://…` | The address the apps use when your own proxy (Caddy, nginx) is in front |
| `ACORN_AUTO_UPDATE=1` | Update every night. `0` turns it off |
| `ACORN_LINK_FOR=72h` | Print a link at the end instead of a code |
| `ACORN_DATA=/path` | Another data folder |
| `ACORN_VOICE=off` | No calls. The ports for them stay closed |
| `ACORN_SANDBOX=off` | Bots run without the sandbox. They can then read everything Acorn stores |
| `ACORN_ACME_URL=https://…` | Another certificate authority that speaks ACME |

## Docker

The installer is the better way, because it also sets up calls and updates. If you want Docker:

```bash
git clone https://github.com/AC40/acorn-app && cd acorn-app
docker build -f deploy/Dockerfile -t acorn-server:latest .
ACORN_PUBLIC_URL=http://my-server.my-tailnet.ts.net:7777 docker compose -f deploy/compose.yaml up -d
docker compose -f deploy/compose.yaml exec acorn acorn pair
```

Each bot runs in a sandbox inside the container. Docker's standard filters forbid that, so `compose.yaml` turns them off for this container. On Ubuntu 24.04 and newer the machine itself must also allow it. Save this as `/etc/apparmor.d/bwrap` and run `sudo apparmor_parser -r /etc/apparmor.d/bwrap`:

```
abi <abi/4.0>,
include <tunables/global>

profile bwrap /usr/bin/bwrap flags=(unconfined) {
  userns,
}
```

When the sandbox does not work, the container does not start and says why.

## Remove it

```bash
curl -fsSL https://github.com/AC40/acorn-app/releases/latest/download/install.sh | bash -s -- --uninstall
```

With root: `| sudo bash -s -- --uninstall`. Your bots and chats stay in the data folder (`~/.acorn`, or `/var/lib/acorn/data`). Delete that folder yourself when you do not need them.

## When something does not work

- **"There is no certificate yet"**: the ports 80 and 443 are closed in the firewall of your provider, or your domain does not point to the machine. Fix it, then run `sudo systemctl restart acorn`. Let's Encrypt pauses for an hour after 5 failed tries.
- **The app cannot connect**: open the address with `/api/info` at the end in the browser of the same device. If it shows a short text with the name of your server, the address is right. If not, the device is not in the same network or Tailscale is off.
- **"The sandbox for bots does not work"**: the machine forbids user namespaces. Some small virtual servers (OpenVZ, LXC) do. Take a machine with a kernel of its own (KVM).
- **A bot cannot start its brain**: look at **Settings › Agents & API Keys**, and run `acorn doctor`.
