# Self-Hosting Acorn

Acorn runs as a single Go binary (`acorn`) storing everything in one SQLite database. One command sets it up on a home server, a Mac mini, or a rented VPS.

## Requirements

An always-on Linux machine (Ubuntu 24.04+, Debian, Fedora, Arch) or Mac (**macOS 14+**):

| Tier | CPU | RAM | Disk | Best for |
|---|---|---|---|---|
| **Minimum** | 1–2 vCPUs (x86-64 or ARM64) | 1–2 GB free | 5 GB free | Trying Acorn with 1–2 bots *(1 GB for API-key bots; 2 GB for ACP coding agents)* |
| **Recommended** | 2–4 vCPUs (x86-64 or ARM64) | 4 GB | 20+ GB SSD | Everyday use with several active bots, background tasks, routines, and voice mode *(e.g. a Mac mini or a small KVM VPS)* |
| **With Meeting Bot** | 4+ vCPUs (**Linux x86-64**) | 8 GB+ | 30+ GB SSD | Self-hosted [Attendee](CALLS.md) joining calls *(requires Docker, +5 GB for images, +2–4 GB RAM per concurrent call, ~85 MB/hr audio)* |

- **Why RAM matters:** The `acorn` server itself uses ~35 MB of RAM; each active ACP agent (Claude Agent, Codex, etc.) uses ~200–500 MB while running a turn.
- **VPS virtualization:** Use a **KVM** VPS (not OpenVZ or restricted LXC) so Linux unprivileged user namespaces work for the `bubblewrap` bot sandbox.
- **Model brain:** Bring an existing subscription (Claude, ChatGPT/Codex, Cursor, etc.) or a provider API key—configured inside the app after pairing.

---

## Install

### Home machine or personal workstation

Run as your normal user:

```bash
curl -fsSL https://github.com/AC40/acorn-app/releases/latest/download/install.sh | bash
```

The installer adds any missing dependencies (`Node.js`, `uv`, and `bubblewrap` on Linux), registers Acorn as a user service, and prints a server URL, a 6-digit pairing code, and a QR code.

**Accessing away from home:** By default your server is reachable only on your local network. Install [Tailscale](https://tailscale.com) (free for personal use) on both the server and your Apple devices so nothing is exposed to the public internet, then re-run the install command to see your Tailscale URL.

### Cloud VPS (automatic HTTPS)

Any KVM VPS provider works. A small instance (2 vCPUs, 4 GB RAM) comfortably runs a handful of active bots. On Ubuntu 24.04 or newer, run the installer as root:

```bash
curl -fsSL https://github.com/AC40/acorn-app/releases/latest/download/install.sh | sudo bash
```

Running as root sets up a dedicated `acorn` system user, systemd service, and automatic HTTPS via Let's Encrypt:

- **Without a domain:** Acorn automatically uses an `sslip.io` hostname derived from your server's IP (e.g. `203-0-113-7.sslip.io`).
- **With your own domain:** Point an A/AAAA record to the server first, then run:
  ```bash
  curl -fsSL https://github.com/AC40/acorn-app/releases/latest/download/install.sh | sudo ACORN_DOMAIN=acorn.example.com bash
  ```

**Firewall ports:** Allow inbound **80/TCP** and **443/TCP** (HTTPS + Let's Encrypt), plus **7881/TCP** and **7882/UDP** if you use voice calls.

**No-SSH provisioning:** Paste [`deploy/cloud-init.yaml`](../deploy/cloud-init.yaml) into your VPS provider's *User Data* field when creating the server.

---

## Pair Your Apps

Install the [Mac app](MAC.md) and [iPhone app](IPHONE.md), then pair using either method:

| On the server | In the app |
|---|---|
| `acorn pair` | Scan the QR code, or enter the URL and 6-digit code (valid 10 minutes). |
| `acorn pair --link 72h` | Open the one-time link on your Mac or iPhone (valid 72 hours). Share only over a private channel—whoever opens it first pairs. |
| `acorn pair --rights chat` | The same, but the device may only chat. Use `approve` for a device that may also allow or deny requests. |

*(Prefix commands with `sudo` on root-installed servers.)* Revoke any paired device at any time in **Settings › Server & Devices**.

---

## Day-to-Day Maintenance

| Command | What it does |
|---|---|
| `acorn update` | Downloads and installs the latest release after creating a backup. Automatically rolls back if the new binary fails to start. In the app: **Settings › Server › Software update**; servers installed as root, Docker and hand-started servers show the command instead. |
| `acorn backup` | Exports an archive containing chats, files, settings, and your secrets master key. Store it securely. |
| `acorn restore <file>` | Restores a backup—including migrating to a brand-new server. |
| `acorn doctor` | Checks the data folder, the vault key, the database, the sandbox, the limits of the bots, Node.js, the port and the disk. In the app: **Settings › Server › Troubleshooting**, which also checks agents and backups. |
| `acorn where` | Prints the active server address and data directory. |
| `acorn meetings setup` | Sets up the self-hosted call-joining bot (Docker, x86-64, 5 GB disk, 2–4 GB RAM per call). See [Calls & Meetings](CALLS.md). |

*(Prefix with `sudo` on root-installed servers.)*

- **Automatic updates:** Turn on **Settings › Server & Devices › Update automatically**. Acorn then installs a new version one day after it came out, between 4 and 6 in the morning, when no bot works. It makes a backup first and goes back if the new version does not start. It is off until you turn it on. On a root-installed server from before 0.4.2, run the installer once more to add the timer it needs. It does not work inside Docker.
- **Nightly versions:** Turn on **Settings › Server › Nightly versions** to get new things before the next release. They are less tested, so expect faults. ("Nightly" is only the name; they do not come every night.) This switch is for the server, and **Update automatically** then installs them the next night. The Mac app asks whether it should follow; its own switch is in **Settings › About**. The iPhone app follows the Mac that installed it. There is no way back to an older version: when you turn the switch off, yours stays until the next release. In Docker, also put `ACORN_VERSION=nightly` into `.env`, and take it out again after you turn the switch off.
- **Automatic backups:** Enable scheduled backups in **Settings › Backup & Storage**.
- **Copies in another place:** Set up **Copy to another place** on the same page. Each automatic backup then goes, locked with your password, over SFTP to another computer. Acorn reads each copy back to check it, so the traffic is twice the size of the backup. To move to a new server, set up the same place and password there, then choose **Show Copies…**. Keep the password outside the server: without it nobody can open the copies.
- **Several addresses:** The server tells paired apps its address at home, on Tailscale, and the public one you have set. The app uses the one that answers, and changes when you change the network. **Settings › Server › Addresses** shows them; there you can add one, such as that of your own proxy, or remove one. The app signs in only where your server has proven who it is.
- **Logs:**
  - Linux (user install): `journalctl --user -u acorn -f`
  - Linux (root install): `journalctl -u acorn -f`
  - macOS: `~/.acorn/logs/acorn.log`
  - **Settings › Server & Devices › Diagnostics** in the app saves the last lines, without what is private, together with the checks of the server. **Detailed log** there also writes down every request, until the server starts again.

### Going back from 0.4.6 to 0.4.5

0.4.6 changes the database, and 0.4.5 cannot read it then. **Swapping only the program does not work**, and neither does restoring the backup with 0.4.6. You need the backup that the update made with 0.4.5. **Everything after the update is lost**: messages, files, memories and settings.

These steps are for a Linux server that you installed without root. `acorn where` shows the data folder if it is not `~/.acorn`.

```bash
acorn backup --list                                   # note the id of the backup made by the update
systemctl --user stop acorn
cp ~/.local/bin/acorn.previous ~/.local/bin/acorn     # 0.4.5, kept by the update
mkdir ~/acorn-0.4.6 && mv ~/.acorn/acorn.db* ~/acorn-0.4.6/
acorn restore --yes <id>
systemctl --user start acorn
```

`acorn version` must say 0.4.5 after the third step. If it does not, stop there and start the server again: a later update has replaced that copy. Turn off **Update automatically**, or the server installs 0.4.6 again at night. Delete `~/acorn-0.4.6` when all is well.

---

## Installer Environment Variables

Set variables before `bash` (and after `sudo`, if used). Re-running the installer updates only the options you pass; previous settings are preserved.

| Variable | Description |
|---|---|
| `ACORN_NAME="Home"` | Display name shown in the apps |
| `ACORN_DOMAIN=…` | Enable HTTPS for this hostname (`auto` uses `sslip.io`; `off` disables TLS) |
| `ACORN_PORT=7777` | Listen port when running without a domain |
| `ACORN_PUBLIC_URL=https://…` | External URL advertised to apps when sitting behind your own reverse proxy (Caddy, nginx) |
| `ACORN_AUTO_UPDATE=1` | Turn on automatic updates at night (`0` turns them off). The same switch as in the app |
| `ACORN_LINK_FOR=72h` | Print a one-time pairing link at the end instead of a 6-digit code |
| `ACORN_DATA=/path` | Custom data directory (default `~/.acorn` or `/var/lib/acorn/data`) |
| `ACORN_VOICE=off` | Disable voice mode and keep voice ports closed |
| `ACORN_SANDBOX=off` | Disable the bot sandbox (bots will be able to read Acorn's data directory). `bwrap` (Linux) or `seatbelt` (macOS) makes the server refuse to start when the sandbox does not work |
| `ACORN_SANDBOX_DOCKER=show` | Let bots reach Docker's socket (they are then root on this machine) |
| `ACORN_ACME_URL=https://…` | Custom ACME directory URL |
| `ACORN_RELEASE_URL=https://…` | Take releases from another address: a mirror, or releases of your own |
| `ACORN_RELEASE_KEY=…` | The public key that signs the releases there. Not needed for a mirror of the official releases. `none` takes unsigned releases (not advised) |

### How releases are checked

Every release has a file `SHA256SUMS` with the checksums of all its files, and an Ed25519 signature of it (`SHA256SUMS.sig`, and `SHA256SUMS.sshsig` for `ssh-keygen`). The installers, `acorn update` and the Mac app contain the public key. They refuse a release that is not signed, that somebody changed, or that is older than what is installed. The check needs OpenSSL 3 or OpenSSH 8.1; the installer adds OpenSSL on Linux when both are missing.

The first install trusts the installer script itself, which comes over HTTPS from GitHub. After that, each update is checked with the key you already have.

To make **releases of your own**, run `tools/release.sh key` once. It makes a key pair and prints the public key. Then set `ACORN_RELEASE_URL` and `ACORN_RELEASE_KEY` when you run the installer; it keeps both for automatic updates. When you run `acorn update` by hand, set them there too.

---

## Docker

The native installer is recommended because it handles voice mode, self-updates, and sandboxing automatically. If you prefer Docker:

```bash
mkdir acorn && cd acorn
curl -fsSLO https://raw.githubusercontent.com/AC40/acorn-app/main/deploy/compose.yaml
echo "ACORN_PUBLIC_URL=http://my-server.my-tailnet.ts.net:7777" > .env
docker compose up -d
docker compose exec acorn acorn pair
```

`ACORN_PUBLIC_URL` is the address your phone and Mac use for this machine. The image `ghcr.io/ac40/acorn-app` is for x86-64 and ARM64. GitHub builds it from the source of each release, and you can check that:

```bash
gh attestation verify oci://ghcr.io/ac40/acorn-app:latest -R AC40/acorn-app
```

**Update:** make a backup, then get the new image. Your data is in the volume `acorn-data` and stays. `acorn update` does not work inside Docker.

```bash
docker compose exec acorn acorn backup
docker compose pull && docker compose up -d
```

There is no automatic way back as with the native installer: a new version can change the database, and the old one cannot read it then. To stay on one version, add `ACORN_VERSION=0.4.0` (for example) to `.env`.

**Build it yourself:** in a checkout of the repository, with the address in `deploy/.env`, run `docker compose -f deploy/compose.yaml up -d --build`. If you built the image before there was a ready one, get the new source with `git pull`; the next `docker compose -f deploy/compose.yaml pull` and `up -d` use the ready image and the same data.

Because Acorn sandboxes each bot inside the container with `bubblewrap`, `deploy/compose.yaml` relaxes Docker's default seccomp/AppArmor filters for the `acorn` service. On **Ubuntu 24.04+**, the host also needs an AppArmor profile permitting unprivileged user namespaces for `bwrap`. Save this to `/etc/apparmor.d/bwrap` and run `sudo apparmor_parser -r /etc/apparmor.d/bwrap`:

```
abi <abi/4.0>,
include <tunables/global>

profile bwrap /usr/bin/bwrap flags=(unconfined) {
  userns,
}
```

If the sandbox cannot start, the container exits immediately and explains why.

---

## Uninstall

```bash
curl -fsSL https://github.com/AC40/acorn-app/releases/latest/download/install.sh | bash -s -- --uninstall
```

For root installs, use `| sudo bash -s -- --uninstall`. Your data directory (`~/.acorn` or `/var/lib/acorn/data`) is left intact; remove it manually if you want everything wiped.

---

## Troubleshooting

- **"There is no certificate yet"** — Ports 80 and 443 are blocked in your VPS firewall, or DNS isn't pointing at the server yet. Fix that and run `sudo systemctl restart acorn`. Note that Let's Encrypt rate-limits after 5 failed attempts for an hour.
- **App can't connect** — Open `<server-url>/api/info` in a browser on the same Mac or iPhone. If you see a small JSON response with your server name, the address is reachable; otherwise check Wi-Fi or Tailscale.
- **"The sandbox for bots does not work"** — On Linux, your host kernel disables unprivileged user namespaces (common on OpenVZ and some LXC containers). Use a KVM-based VPS instead. On a Mac, the server itself was probably started inside another sandbox; start it from Terminal or with the installer.
- **A bot's program was stopped, or ends with "Killed"** — The bot reached a [limit](SAFETY.md#limits-of-each-bot). Change it in **Settings › Server & Devices › Limits** or in the bot's settings.
- **A bot cannot open a website, or a program says "403" or "CONNECT tunnel failed"** — The bot may open only some websites, or none. Change it in the bot's settings under **Access**, see [Which websites a bot can open](SAFETY.md#which-websites-a-bot-can-open).
- **Bot fails to start its brain** — Check **Settings › Brains** in the app and run `acorn doctor` on the server.
