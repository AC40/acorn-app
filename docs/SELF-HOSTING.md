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

*(Prefix commands with `sudo` on root-installed servers.)* Revoke any paired device at any time in **Settings › Server & Devices**.

---

## Day-to-Day Maintenance

| Command | What it does |
|---|---|
| `acorn update` | Downloads and installs the latest release after creating a backup. Automatically rolls back if the new binary fails to start. |
| `acorn backup` | Exports an archive containing chats, files, settings, and your secrets master key. Store it securely. |
| `acorn restore <file>` | Restores a backup—including migrating to a brand-new server. |
| `acorn doctor` | Checks dependencies, permissions, sandbox, and connectivity. |
| `acorn where` | Prints the active server address and data directory. |
| `acorn meetings setup` | Sets up the self-hosted call-joining bot (Docker, x86-64, 5 GB disk, 2–4 GB RAM per call). See [Calls & Meetings](CALLS.md). |

*(Prefix with `sudo` on root-installed servers.)*

- **Nightly auto-updates (Linux):** Re-run the installer with `ACORN_AUTO_UPDATE=1` before `bash`.
- **Automatic backups:** Enable scheduled backups in **Settings › Backup & Storage**, and periodically copy archives off-machine.
- **Logs:**
  - Linux (user install): `journalctl --user -u acorn -f`
  - Linux (root install): `journalctl -u acorn -f`
  - macOS: `~/.acorn/logs/acorn.log`

---

## Installer Environment Variables

Set variables before `bash` (and after `sudo`, if used). Re-running the installer updates only the options you pass; previous settings are preserved.

| Variable | Description |
|---|---|
| `ACORN_NAME="Home"` | Display name shown in the apps |
| `ACORN_DOMAIN=…` | Enable HTTPS for this hostname (`auto` uses `sslip.io`; `off` disables TLS) |
| `ACORN_PORT=7777` | Listen port when running without a domain |
| `ACORN_PUBLIC_URL=https://…` | External URL advertised to apps when sitting behind your own reverse proxy (Caddy, nginx) |
| `ACORN_AUTO_UPDATE=1` | Enable nightly self-updates (`0` to disable) |
| `ACORN_LINK_FOR=72h` | Print a one-time pairing link at the end instead of a 6-digit code |
| `ACORN_DATA=/path` | Custom data directory (default `~/.acorn` or `/var/lib/acorn/data`) |
| `ACORN_VOICE=off` | Disable voice mode and keep voice ports closed |
| `ACORN_SANDBOX=off` | Disable `bubblewrap` sandboxing (bots will be able to read Acorn's data directory) |
| `ACORN_ACME_URL=https://…` | Custom ACME directory URL |

---

## Docker

The native installer is recommended because it handles voice mode, self-updates, and sandboxing automatically. If you prefer Docker:

```bash
git clone https://github.com/AC40/acorn-app && cd acorn-app
docker build -f deploy/Dockerfile -t acorn-server:latest .
ACORN_PUBLIC_URL=http://my-server.my-tailnet.ts.net:7777 docker compose -f deploy/compose.yaml up -d
docker compose -f deploy/compose.yaml exec acorn acorn pair
```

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
- **"The sandbox for bots does not work"** — Your host kernel disables unprivileged user namespaces (common on OpenVZ and some LXC containers). Use a KVM-based VPS instead.
- **Bot fails to start its brain** — Check **Settings › Brains** in the app and run `acorn doctor` on the server.
