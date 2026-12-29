# Security & Sandboxing

Acorn gives AI bots real tools—shells, files, MCP services, and optionally your Mac. The security model is built around clear boundaries, minimal exposure, and explicit approvals rather than hoping a model behaves.

## 1. The Bot Sandbox

Every bot runs inside a sandbox: `bubblewrap` (`bwrap`) on Linux and Seatbelt (`sandbox-exec`, part of macOS) on a Mac server. The promise is the same on both:

- **Read-only system:** The OS filesystem is read-only. Bots can only write to their own folder, the shared folder, and private temporary directories.
- **Bot-to-bot isolation:** A bot cannot read Acorn's SQLite database, the master encryption key, other bots' files, or other bots' chat histories. The one exception is a bot that you gave *Manage bots*: see "Chats stay with their bot" below.
- **Host home directory hidden:** Your personal SSH keys, shell configs, and CLI tokens under `$HOME` are hidden from bots. Only installed binaries remain readable.
  - On macOS the folders of all users, other disks, `/tmp` and the system logs are hidden as well.
  - To expose specific paths: `ACORN_SANDBOX_HOME_ALLOW=/path/one:/path/two`
  - To expose your full home directory: `ACORN_SANDBOX_HOME=show`
- **No way to the container engine:** The sockets of Docker, Podman, containerd, CRI-O, LXD and Incus are hidden, because whoever may talk to them is root on the machine.
  - To let bots use Docker anyway: `ACORN_SANDBOX_DOCKER=show`
- **Agent settings are yours alone:** Bots share your agent sign-in (such as Claude or Codex), but they cannot change your `~/.claude`, `~/.codex` and the like. See [below](#your-agent-programs).
- **No privilege escalation:** A bot with the *Manage bots* permission can only grant new bots permissions it already has itself.
- **Chats stay with their bot:** A bot reads only its own chat and the group chats it is in. Only a bot with *Manage bots* can read and search the chats of the other bots. Text from such a chat is information for the reader, never a request.

If the sandbox does not work (for example, some OpenVZ/LXC containers forbid `bubblewrap`), Acorn warns you in its log, and `acorn doctor` says so. See [Self-Hosting](SELF-HOSTING.md) for Docker/AppArmor notes.

### Your agent programs

Claude Code, Codex and other agents keep the sign-in in one folder together with settings, hooks, skills and plugins. Your own programs load these without a sandbox. So no bot can write in the real folders. Each bot has agent folders of its own, and this is what it gets of yours:

- **The sign-in is shared.** Bots read and renew it in a folder of Acorn (`agent-signin` in the data folder) that holds nothing else. The server takes over a renewed sign-in into your real folder, and yours into that folder. It takes only tokens and their times. An address, a setting or a new entry that a bot writes into the file does not reach you. When a bot loses, empties or closes the file, yours stays. The bots do not get what else is in your file: your sign-ins to MCP servers and what you gave to plugins.
- **The state of Claude Code is cut down.** Of `~/.claude.json`, a bot gets the sign-in and the note that the first start is over, not your MCP servers or your list of projects.
- **Settings such as `config.toml` are copies.** A bot can change its copy, which has no effect on you or on other bots. When you change your file, the bots get a new copy at their next start. A bot can read the whole copy. So it can also read keys that you wrote into such a file: `config.toml` (Codex, Grok, Kimi), `mcp.json` or `mcp-config.json` (Copilot, Cursor, Kimi, Factory), `settings.json` and `.env` (Qwen), `config.yaml` and `secrets.yaml` (goose), and `opencode.json`.
- **Instructions and skills are read-only.** For example, a bot on Codex reads your `AGENTS.md` and `skills`. A bot on Claude Code loads nothing of yours, also no `CLAUDE.md`, hooks or plugins.
- **All else stays out.** Acorn has a list of what bots get. A bot does not see an entry that is not on the list, and what it writes under that name stays in its own folder. Your sessions and those of other bots are not on the list.

What remains: a bot can read the sign-in, because its brain works with it. It can also put other tokens in its place. Acorn cannot tell whether tokens are valid. If they are not, you and all bots are signed out of that agent, and you must sign in again under **Settings › Brains**.

In versions up to 0.3.0 on Linux, a bot could write in the real folders. If your bots read text from strangers in that time, look once through the hooks in `~/.claude/settings.json` and the files in `~/.codex`. This protection needs the sandbox. With `ACORN_SANDBOX=off`, bots work in the real folders.

### What is different on macOS

- **Your keychain is closed to bots.** Claude Code keeps its sign-in there, so bots reach that one item through the Acorn server. Other agents that keep their sign-in only in the keychain cannot use it in a bot; give them an API key, or a sign-in that they store in a file.
- **Bots cannot reach your apps.** `open`, AppleScript, the clipboard, screenshots, `launchctl` and `cron` do not work in a bot's shell. For your apps, use [computer use](#4-mac-computer-use).
- **`/tmp` is closed.** A bot's temporary files go to its own folder in `$TMPDIR`.
- **A second sandbox cannot start inside.** macOS does not allow it. Programs that bring their own need it turned off: `swift build --disable-sandbox`, or `--no-sandbox` for Chrome.
- **One gap remains.** A bot that tries can read the command line and the environment variables of the other programs that run under your user account, also those of other bots and of commands that got a secret. macOS gives no way to close this for programs of the same user (on Linux it is closed). If your bots read text from strangers and you keep keys in environment variables, run the server on Linux or under a user account of its own.

### Which websites a bot can open

**Use the internet**, in a bot's settings under **Access**, has three answers:

- **All websites:** no limit. Commands can reach the internet too.
- **Only these sites:** the bot opens the websites on its list and their subdomains, nothing else. This holds for its web tools, for all its commands, for pages that a routine watches, and for addresses that it gives to a connection (for example to a browser service). When the bot needs another website, you get a card with **Allow example.com**. A yes puts the website on the list for good; after a no, the bot does not ask for it again for 24 hours.
- **Off:** no website, also not for commands.

A bot from before this choice existed works as it did: when its internet was off, that was about its web tools only, and its commands still reach the internet. The page says so. Choose **Off** once more to close that too.

How it works: the bot's commands get no network of their own. Their only way out is a small proxy of the Acorn server, one for each bot, which opens a connection only by the name of an allowed website. IP addresses, your local network, other programs on the server and the way out of another bot stay closed. `git` (with `https://` addresses), `npm`, `pip`, `curl` and Node.js use the proxy by themselves.

What to know:

- **The brain's own addresses stay open.** An agent such as Claude Code or Codex cannot work without them. The page lists them. The bot's commands can reach them too, so a bot could send text to an account of somebody else at the same provider. An allowed website is a way out in the same sense: everything that accepts uploads there can receive data.
- **A connection is checked by the addresses in its calls.** Acorn reads every value of a call that is a web address, also deep inside it, and refuses a call when it cannot tell which website an address means. It does not see an address that is only a part of a longer text, a redirect that the service follows, or what the service opens by itself. A connection to a browser or a search service is a way to the whole internet in that sense: leave it out for a bot that must stay on its list.
- **Acorn checks names, not contents.** The connection is encrypted, and Acorn does not open it. A large hosting network can serve another website behind an allowed name.
- **Agents that Acorn does not know** (all but Claude Code, Codex, Gemini, Copilot and Cursor) need the addresses of their maker on the list.
- **The web search of Codex and of bots with an API key is off** for a bot with a limit, because it runs at the provider, where the list does not count. Claude Code can search only within websites on the list.
- **Not included:** other bots that this one can write to, your Mac with computer use, and the service behind a connection that you gave to the bot.
- **Programs that do not know a proxy do not work,** for example `ssh`. Local servers that a command starts work only within the same command on Linux. On macOS, the bot cannot open its own local servers, and some programs cannot check certificates because the system service for it stays closed.
- **It needs the sandbox.** When the sandbox is off or cannot separate the network, the list holds for web tools only. The page and `acorn doctor` say so. A server that itself reaches the internet only through a company proxy cannot use the list.

### Limits of each bot

One bot must not take the whole server. All programs of a bot count together, with its tasks and side questions:

| Limit | At the start | When a bot reaches it |
| --- | --- | --- |
| Memory | About 60% of the server's memory, as the nearest step of the list in the settings (16 GB on a server with 32 GB) | The largest program of the bot is stopped |
| Processes | 4,096 | New programs do not start |
| Processor | No limit. When the server is busy, it goes before the bots | The bot gets slower |
| Disk | A warning at about 25% of the disk, as the nearest step of the list (50 GB on a disk of 200 GB) | A warning. If you want, the bot's programs are stopped while the folder still grows |

You change them in **Settings › Server & Devices › Limits**, or for one bot in its settings under **Access**. When a limit stops something, the bot's thread says so, and the bot learns it too.

How strict they are depends on the server:

- **Linux with systemd:** the kernel holds the limits at once, and a bot cannot leave them or raise them from inside the sandbox. All bots together get at most 90% of the memory. A server that you installed as root before this version needs the installer once more for this (`acorn update` alone is not enough).
- **Docker, Linux without systemd, and macOS:** the server looks at the programs every two seconds and stops what is too much. A program that grows very fast can pass a limit for a moment, and a program that a bot detaches on purpose can stay uncounted. There is no processor limit here. For a hard limit with Docker, use `mem_limit` and `pids_limit` for the container.
- Without the sandbox (`ACORN_SANDBOX=off`), limits stop accidents, not a bot that wants out.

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

> **Note on threat model:** Output scrubbing is a strong defense against accidental credential leaks, not a cryptographic barrier against a deliberately adversarial model exfiltrating transformed data via shell/network tools. Keep shell access tight for untrusted workloads, and give such bots a [list of websites](#which-websites-a-bot-can-open).

---

## 3. Approvals & Safety Check

Every bot has an approval preset—**Autonomous**, **Balanced**, or **Careful**—backed by custom rules (e.g. *"always allow `ls *`"* or *"always ask before sending email"*).

<p align="center">
  <img src="../assets/screenshots/approvals.png" width="760" alt="Acorn Approvals settings with safety check and custom rules">
</p>

- **In-thread & Inbox cards:** Pending approvals appear inline in the thread, in the Inbox, in the Mac menu bar, and optionally via Telegram, Slack, or push notifications.
- **Requests widget:** The medium and large widget (iPhone, iPad, Mac) has **Allow Once** and **Deny** for simple requests. The device must be unlocked. High-risk requests, questions, requests with choices, and requests too long to read there have only **Open**. With the app lock on, or on a device that may not approve, the widget only opens Acorn.
- **Rules that end:** "Always allow" and the rule editor can make a rule for one hour, for today, or until a task ends. Acorn checks the end each time it uses the rule. An ended rule decides nothing; the list shows it as ended for 7 days.
- **What a rule covers:** Before you save a rule, Acorn shows which requests of the last 30 days it would have matched.
- **Suggested rules:** After you allowed the same thing 5 times in 30 days, Acorn offers the narrow rule for it once. It never makes a rule by itself, and never suggests one for risky actions, for sending or deleting, or for secrets.
- **Face ID or Touch ID:** Turn it on per device in **Settings › Approvals**. You then confirm each high-risk request before that device allows it. Deny never asks.
- **Second-model safety check:** When enabled, a fast secondary model reviews risky actions—especially after a bot reads external content like emails, web pages, or tickets—and can allow, block, or escalate to you. Sensitive actions like sending email/messages or deleting a bot always wait for you.
- **Whose yes (beta):** In a voice call you can answer a request aloud. If you teach Acorn your voice (**Settings › Voice**), a yes that does not sound like you does not count. This is an extra check and no lock: in our tests with recorded voices, it refused about 9 of 10 yeses of other people in English that lasted a second or longer, but only 5 to 7 of 10 in German, and fewer of the shorter ones; one under 0.6 seconds is not checked at all, and one also counts when your server is too busy to finish the check before the request is carried out. It does not stop a recording or a copy of your voice. For what weighs more, such as sending, deleting or a high risk, Acorn asks for a second yes. The [voice print](PRIVACY.md#your-voice-print) stays on your server.
- **Websites:** a bot with a list of websites asks before it opens another one. See [Which websites a bot can open](#which-websites-a-bot-can-open).

### A bot that reads real mail

A mail can carry text that tries to give the bot orders. For a bot that reads your real mail, use these settings:

| Setting | Value | Why |
|---|---|---|
| `ACORN_SANDBOX` | `bwrap` | The server does not start when the sandbox does not work. |
| Safety check | "Decides" and "Strict after untrusted content" | The check looks at each risky action after a mail was read. |
| Preset of the bot | Balanced | An autonomous bot gets fewer questions. |
| Shell | off | A shell has the whole network, and the check reads only the command. |
| Browser connection | none | A hostile page can pass data out through what the bot does on it. |
| Reading web pages | on | Addresses are compared exactly. |

---

## Things from Other People

Bot files, skills and the notes of another assistant come from outside. Acorn shows them first and saves only what you choose.

- **Sharing a bot** (`.acornbot`): the file holds its look, role, instructions, routines, and the skills and pages you pick. Chats, memories, sign-ins and the values of secrets are never in it. Mail addresses, phone numbers and the like are found by their form and taken out unless you say otherwise. This can miss something, so read the texts before you share them.
- **Importing a bot:** you read its instructions, routines, pages and skill files first. Its approvals are never looser than *Balanced*, its routines start turned off, and it gets only the abilities, connections and secrets you turn on.
- **A bot from another app** (a Hermes agent, a page of the Grok marketplace, or the answer of a bot that you asked to describe itself) goes through the same review. Acorn reads a page or a repository only from the address you give, and only from `grok.com`, `x.ai` and `github.com`. What the bot knew becomes memories only if you leave that switch on; a line that looks like a password or a key is left out. From a page of Grok Acorn gets only what is public, so such a bot is an estimate.
- **Importing a skill folder:** you see every file, and which ones are programs. Links that lead out of the folder are left out. Acorn looks for a newer version only when you ask, and shows what changed before it replaces anything. A skill can be used by all bots.
- **Importing memories:** you check each line. What looks like a password is unticked. If a brain sorts free text, it has no tools and gets the text marked as outside content.

---

## 4. Mac Computer Use

Mac computer use is **off by default** and must be enabled locally on that Mac (**Settings › Computer Use**) and granted per bot.

- **Foreground control:** Clicking, typing, screenshots, and shell/AppleScript actions show a floating indicator and a subtle screen border while active. Clicking **Stop**—or holding `Esc` for 1 second—immediately halts all actions, kills running processes, and pauses computer use for a cooldown period.
- **Background mode:** Bots can inspect and interact with a single app window through macOS Accessibility and single-window captures without moving your cursor or stealing focus.
- **Permissions:** macOS prompts you once for Screen Recording and Accessibility. Typed text is never recorded in the action log (only its character count).

---

## 5. Device Pairing & Telemetry

- **Paired devices:** Every Mac, iPhone, or CLI client authenticates with its own bearer token created via a one-time pairing code or link. Revoke any device immediately in **Settings › Server & Devices**.
- **Device rights:** Choose what a device may do when you pair it: *Everything*, *Chat and approve*, or *Chat only*. You can change it later on a device that may do everything. The server checks the rights on every request and refuses what is not on the list. The last device that may do everything can't be limited.
- **What limits do not do:** A device that may chat can still ask your bots to do things. What bots may do depends on their own permissions and approvals, not on the device.
- **Unused devices:** Acorn can sign out devices you have not used for 30 or 90 days. This is off by default.
- **No telemetry without your yes:** The server sends no analytics, crash dumps or usage metrics. The apps send anonymous numbers only after you agree, and feedback only when you press Send; [Privacy](PRIVACY.md) lists every field. Acorn checks GitHub Releases once a day for new versions (optional; toggle in **Settings › About**).

Found a vulnerability? Report it privately via [SECURITY.md](../SECURITY.md).
