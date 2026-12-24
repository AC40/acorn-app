# Security & Sandboxing

Acorn gives AI bots real tools—shells, files, MCP services, and optionally your Mac. The security model is built around clear boundaries, minimal exposure, and explicit approvals rather than hoping a model behaves.

## 1. Linux Sandbox (`bubblewrap`)

On Linux, every bot runs inside a `bubblewrap` (`bwrap`) sandbox:

- **Read-only system:** The OS filesystem is mounted read-only. Bots can only write to their own home directory, the shared folder, and private temporary directories.
- **Bot-to-bot isolation:** A bot cannot read Acorn's SQLite database, the master encryption key, other bots' files, or other bots' chat histories.
- **Host home directory hidden:** Your personal SSH keys, shell configs, and CLI tokens under `$HOME` are hidden from bots. Only installed binaries remain readable.
  - To expose specific paths: `ACORN_SANDBOX_HOME_ALLOW=/path/one:/path/two`
  - To expose your full home directory: `ACORN_SANDBOX_HOME=show`
- **Isolated agent config:** Bots share your agent sign-in (such as Claude or Codex), but your personal `CLAUDE.md`, hooks, and plugins are not loaded into bot sessions.
- **No privilege escalation:** A bot with the *Manage bots* permission can only grant new bots permissions it already has itself.

If `bubblewrap` is missing or blocked by your host kernel (for example, some OpenVZ/LXC containers), Acorn warns you. See [Self-Hosting](SELF-HOSTING.md) for Docker/AppArmor notes.

---

## 2. Encrypted Secrets Vault

Passwords, API keys, and tokens live encrypted on the server and are never handed to the model.

<p align="center">
  <img src="../assets/screenshots/secrets.png" width="760" alt="Acorn Secrets vault showing encrypted credentials scoped to specific bots">
</p>

- **In tool calls:** Bots write `{{secret:NAME}}`. Acorn substitutes the real value right before executing the call and scrubs it from all tool outputs.
- **In shell commands:** Bots run `acorn secret run --env VAR=NAME -- <command>` so the value enters only the child process environment.
- **Scoped access:** Restrict each secret to specific bots (or all bots) in **Settings › Access** or **Settings › Secrets**.
- **Approval-gated:** Under the *Balanced* and *Careful* presets, secret usage asks for your approval first. Choosing *Always allow* scopes the rule strictly to that secret (and command).

> **Note on threat model:** Output scrubbing is a strong defense against accidental credential leaks, not a cryptographic barrier against a deliberately adversarial model exfiltrating transformed data via shell/network tools. Keep shell and network permissions tight for untrusted workloads.

---

## 3. Approvals & Safety Check

Every bot has an approval preset—**Autonomous**, **Balanced**, or **Careful**—backed by custom rules (e.g. *"always allow `ls *`"* or *"always ask before sending email"*).

<p align="center">
  <img src="../assets/screenshots/approvals.png" width="760" alt="Acorn Approvals settings with safety check and custom rules">
</p>

- **In-thread & Inbox cards:** Pending approvals appear inline in the thread, in the Inbox, in the Mac menu bar, and optionally via Telegram or push notifications.
- **Second-model safety check:** When enabled, a fast secondary model reviews risky actions—especially after a bot reads external content like emails, web pages, or tickets—and can allow, block, or escalate to you. Sensitive actions like sending email/messages or deleting a bot always wait for you.
- **Network permission note:** Disabling the **Network** ability blocks built-in web-fetch tools. A bot that still has **Run commands** (shell) enabled can still reach the network with tools like `curl`.

---

## 4. Mac Computer Use

Mac computer use is **off by default** and must be enabled locally on that Mac (**Settings › Computer Use**) and granted per bot.

- **Foreground control:** Clicking, typing, screenshots, and shell/AppleScript actions show a floating indicator and a subtle screen border while active. Clicking **Stop**—or holding `Esc` for 1 second—immediately halts all actions, kills running processes, and pauses computer use for a cooldown period.
- **Background mode:** Bots can inspect and interact with a single app window through macOS Accessibility and single-window captures without moving your cursor or stealing focus.
- **Permissions:** macOS prompts you once for Screen Recording and Accessibility. Typed text is never recorded in the action log (only its character count).

---

## 5. Device Pairing & Telemetry

- **Paired devices:** Every Mac, iPhone, or CLI client authenticates with its own bearer token created via a one-time pairing code or link. Revoke any device immediately in **Settings › Server & Devices**.
- **No telemetry without your yes:** The server sends no analytics, crash dumps or usage metrics. The apps send anonymous numbers only after you agree, and feedback only when you press Send; [Privacy](PRIVACY.md) lists every field. Acorn checks GitHub Releases once a day for new versions (optional; toggle in **Settings › About**).

Found a vulnerability? Report it privately via [SECURITY.md](../SECURITY.md).
