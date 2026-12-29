<p align="center">
  <img src="assets/icon.png" width="96" height="96" alt="Acorn">
</p>

<h1 align="center">Acorn</h1>

<p align="center">
  <strong>Self-hosted AI bots that live on your server and feel native on your Mac and iPhone.</strong>
</p>

<p align="center">
  <a href="#quick-start">Quick Start</a> ·
  <a href="docs/README.md">Docs</a> ·
  <a href="docs/SELF-HOSTING.md">Self-Hosting</a> ·
  <a href="docs/MAC.md">Mac</a> ·
  <a href="docs/IPHONE.md">iPhone</a> ·
  <a href="docs/PROTOCOL.md">Protocol</a>
</p>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/screenshots/hero-dark.png">
    <source media="(prefers-color-scheme: light)" srcset="assets/screenshots/hero-light.png">
    <img src="assets/screenshots/hero-light.png" width="880" alt="Acorn on macOS showing a live bot thread, approval card, memory, routines, and files">
  </picture>
</p>

Acorn gives each of your AI bots a permanent home on a machine you control: one continuous conversation, a sandboxed workspace and shell, long-term memory, and scheduled routines. You control everything from native SwiftUI apps on macOS and iOS.

Your bots aren't tied to a single model or vendor. Swap brains mid-thread—between ACP coding agents (Claude Agent, Codex, Gemini CLI, Cursor, GitHub Copilot, OpenCode, and the rest of the [ACP registry](https://agentclientprotocol.com)) or direct API keys—while memory, secrets, approvals, routines, and tools stay intact.

---

## Quick Start

Want a coding agent to do it? [Copy the prompt](#let-your-agent-install-it).

### 1. Run the server

On a Linux machine or Mac that stays on *(minimum: 1–2 vCPUs / 2 GB RAM / 5 GB disk; recommended: 2–4 vCPUs / 4 GB RAM / 20+ GB SSD, or 8 GB on Linux x86-64 if running the call-joining bot)*:

```bash
curl -fsSL https://github.com/AC40/acorn-app/releases/latest/download/install.sh | bash
```

On a VPS, run as root (`| sudo bash`) to automatically configure HTTPS with Let's Encrypt. See [Self-Hosting](docs/SELF-HOSTING.md) for full specs, custom domains, Docker, cloud-init, and Tailscale.

### 2. Install the Mac app

Requires macOS 26 (Apple silicon or Intel):

```bash
curl -fsSL https://github.com/AC40/acorn-app/releases/latest/download/install-mac-app.sh | bash
```

Prefer a DMG? Download it from [Releases](https://github.com/AC40/acorn-app/releases/latest) and see the [Mac guide](docs/MAC.md).

### 3. Pair and pick a brain

Enter the server address and 6-digit pairing code printed by the installer (or open a pairing link), sign in to an agent subscription or add an API key, and create your first bot.

### 4. Add your iPhone

Requires iOS 26. In the Mac app, open **Settings › Devices › Acorn for iPhone**—Acorn signs and installs itself onto your phone using your free Apple account and renews automatically over Wi-Fi. Details in the [iPhone guide](docs/IPHONE.md).

### Let your agent install it

Paste this into Claude Code, Codex, or any other agent that can run commands:

```text
Install Acorn (self-hosted AI bots) for me. First read this guide in full, with
curl if your fetch tool only gives you a summary, and follow it:
https://raw.githubusercontent.com/AC40/acorn-app/main/docs/SELF-HOSTING.md

1. Ask me where the server should run: this machine, another machine I can
   reach over SSH, or a VPS. Check that it meets the requirements.
2. Run the installer from the guide: as my normal user on a home machine or
   Mac, as root on a VPS. Ask me before you use sudo, open firewall ports or
   change DNS. Do not turn off the sandbox.
3. Run `acorn doctor` and fix what it reports. Then check that
   <server address>/api/info answers from outside the server. If it does not,
   tell me what blocks it.
4. If I am on a Mac with macOS 26, offer to install the Mac app too:
   https://raw.githubusercontent.com/AC40/acorn-app/main/docs/MAC.md
5. Run `acorn pair` and give me the server address and the 6-digit code. The
   code is valid for 10 minutes. On a root install, use `sudo acorn …`.

I sign in to my AI accounts in the app myself. Do not ask me for API keys.
```

> Keep up to date with `acorn update` on the server and **Settings › About** on the Mac. Want to host Acorn for friends or clients? Read [Hosting for Others](docs/HOSTING.md).

---

## What It Does

### Any brain, swappable anytime

Sign in with your existing subscriptions (Claude, ChatGPT/Codex, Cursor, Copilot, Gemini CLI, and any other ACP agent) or plug in API keys from Anthropic, OpenAI, OpenRouter, Google, or any OpenAI-compatible endpoint. Because Acorn exposes memory, routines, secrets, approvals, and Mac control as MCP tools, switching models mid-thread doesn't break how a bot works.

<p align="center">
  <img src="assets/screenshots/brains.png" width="760" alt="Acorn Brains settings listing Claude Agent, Codex, Cursor, Gemini CLI, GitHub Copilot, and more">
</p>

### Clear boundaries, no blind trust

Every bot runs in its own sandbox (`bubblewrap` on Linux, Seatbelt on macOS) with read-only system access and no view into your home directory or other bots' files. Manage abilities, MCP services, mail accounts, and encrypted secrets in one matrix—and gate risky actions with presets (*Autonomous*, *Balanced*, *Careful*), custom rules, and an optional second-model safety check.

<p align="center">
  <img src="assets/screenshots/access.png" width="760" alt="Acorn Access matrix controlling abilities, services, and secrets per bot">
</p>

Secrets stay encrypted in the vault. Bots reference `{{secret:NAME}}` (or `acorn secret run` in the shell); Acorn injects the value just before execution and scrubs it from outputs so models never see raw credentials. Read more in [Security & Sandboxing](docs/SAFETY.md).

### Built for day-to-day work

- **Persistent memory** — Bots remember facts across sessions and model swaps; their memory is a folder of files that you can read, edit and delete in the app.
- **Routines & triggers** — Run prompts on schedules (*"weekdays at 8:00"*, intervals, cron) or react to incoming email, calendar events, watched pages and webhooks.
- **Bot-to-bot & group chats** — Bots can message each other, delegate background tasks while keeping chat free, or collaborate with you in shared threads.
- **Skills from anywhere** — Import whole skill folders from GitHub, a zip or a folder. You can read every file before it is installed, and Acorn looks for updates only when you ask.
- **Bots as files** — Share a bot as an `.acornbot` file, without chats, memories or secrets, and import bots of others with everything turned off until you say yes.
- **Bring your bots** — Import a Hermes agent, a Grok Bot by its link (from the marketplace, or one that somebody shared), or any other bot: send it one prompt and paste its answer.
- **Bring your history** — Import what ChatGPT, Claude or another assistant knows about you, line by line.
- **Meetings & calls** — Send a self-hosted bot into Meet, Teams, Zoom, or Webex, or record directly on your Mac or iPhone for transcripts, summaries, and action items. See [Calls & Meetings](docs/CALLS.md).
- **Mac computer use** — Let approved bots see your screen, click, type, or work quietly in the background via Accessibility—with an always-visible Stop button (or hold `Esc`).
- **Voice mode** — Natural, interruptible voice conversations over LiveKit, with ElevenLabs, OpenAI or your own speech server, plus on-device dictation.
- **Interactive pages** — Bots can create live tables, kanban boards, charts, and calendars you can edit right in the app.
- **Connections & channels** — Connect any MCP server (with in-app OAuth), IMAP mail accounts, Apple Calendar/Mail/Notes/Reminders, Telegram, and Slack.

### Native Mac & iPhone craft

Designed for macOS 26 and iOS 26 with three themes (*Acorn*, *Quiet*, and *Glass*, each in light and dark), folded-paper tangram avatars that animate into what a bot is doing, full keyboard navigation (`⌘K` command palette, `⌘/` shortcuts), widgets, and a share sheet.

<table>
  <tr>
    <td width="50%"><img src="assets/screenshots/tangrams.png" alt="Tangram avatar picker with 16 shapes and color palettes"></td>
    <td width="50%"><img src="assets/screenshots/themes.png" alt="Acorn, Quiet, and Glass theme settings"></td>
  </tr>
</table>

---

## Documentation

| Guide | What's inside |
|---|---|
| [Documentation Index](docs/README.md) | Full map of user guides, hosting docs, and architecture references |
| [Self-Hosting](docs/SELF-HOSTING.md) | Home servers, Tailscale, VPS with HTTPS, Docker, backups, and CLI commands |
| [Mac App](docs/MAC.md) | Installing, opening unsigned builds, updates, and uninstalling |
| [iPhone App](docs/IPHONE.md) | Installing with a free Apple account, automatic renewal, AltStore & Sideloadly |
| [Calls & Meetings](docs/CALLS.md) | Meeting bot setup (Attendee), local recording, transcripts, Zoom, and calendars |
| [Privacy](docs/PRIVACY.md) | What the apps send to the makers of Acorn, and when |
| [Security & Sandboxing](docs/SAFETY.md) | Bubblewrap isolation, secret vault, approvals, safety checks, and Mac control |
| [Hosting for Others](docs/HOSTING.md) | One-server-per-user hosting with Hetzner, sizing, and legal considerations |
| [Client Protocol](docs/PROTOCOL.md) | Complete HTTP & WebSocket API contract between `server/` and `apple/` |

---

## Repository Layout

| Path | Description |
|---|---|
| [`server/`](server/README.md) | Single-binary Go server (`acorn`) with SQLite storage, ACP runtime, MCP gateway, voice, and meetings |
| [`apple/`](apple/README.md) | Native SwiftUI apps for macOS and iOS (`AcornKit`, `AcornModules`, app targets, extensions) |
| [`deploy/`](deploy/README.md) | Installers (`install.sh`, `install-mac-app.sh`), Dockerfile, Compose, and cloud-init |
| [`tools/`](tools/README.md) | Release packaging, Hetzner hosting, scratch servers, and UI testing datasets |
| [`docs/`](docs/README.md) | User guides, protocol specification, and UI component guidelines |

## Development

```bash
# Server (Go)
cd server && go test ./...
cd server && go run ./cmd/acorn setup --data /tmp/acorn-dev   # once: the key and a pairing code
cd server && go run ./cmd/acorn serve --data /tmp/acorn-dev

# Apple apps (Xcode 26 + XcodeGen)
cd apple && xcodegen generate         # set your DEVELOPMENT_TEAM in project.yml
cd apple/AcornKit && swift test
```

See [CONTRIBUTING.md](CONTRIBUTING.md) for prerequisites, project conventions, and how protocol and UI changes work.

---

## Privacy, Attribution & License

- **Nothing is sent without your yes.** The apps ask once whether they may count your device with [TelemetryDeck](https://telemetrydeck.com): anonymous numbers, without cookies, names or anything you write. **Help › Send Feedback** sends what you type there, and only when you press Send. [Privacy](docs/PRIVACY.md) lists every field.
- **Updates.** Acorn checks the GitHub releases page every hour (can be turned off in Settings). The app shows when there is a new version. A server can also install it by itself at night, when you turn that on. Who wants new things early turns on nightly versions.
- **Security.** Please report vulnerabilities privately—see [SECURITY.md](SECURITY.md).
- **Third-party icons.** Agent and service logos in `apple/AcornKit/Sources/AcornUI/Resources/Logos` are generated by `apple/Tools/make-logos.mjs` from the [ACP registry](https://agentclientprotocol.com), [lobe-icons](https://github.com/lobehub/lobe-icons) (MIT), and [simple-icons](https://github.com/simple-icons/simple-icons) (CC0). Trademarks belong to their respective owners.
- **License.** Acorn is free software under the [GNU Affero General Public License v3.0](LICENSE) (Copyright © 2026 Aaron Richter). If you modify Acorn and run it as a service for others, you must make your modified source available under the same license. Third-party notices live in [THIRD-PARTY.txt](THIRD-PARTY.txt).
