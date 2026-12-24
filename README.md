<img src="assets/icon.svg" width="64" height="64" alt="">

# Acorn

Acorn is a home for AI bots that you run yourself. Each bot lives on your
server day and night. It has one long conversation with you, its own
computer (a folder and a shell on the server), its own memory and its own
routines. Bots can talk to each other, use your connections (MCP servers),
log in to websites with passwords they never see, and, when you allow it,
act on your Mac.

The brain of a bot is your choice, and you can change it in the middle of a
conversation:

- **An agent** that speaks the Agent Client Protocol (ACP): Claude Agent,
  Codex, Gemini CLI, GitHub Copilot, Cursor, OpenCode and every other agent
  in the public ACP registry. You sign in with your subscription from the
  app; the sign-in runs on the server.
- **An API key**: Anthropic, OpenAI, OpenRouter, Google, or any
  OpenAI-compatible endpoint.

Memory, messages between bots, routines, approvals, secrets and computer
use work the same with every brain, because Acorn gives them to the brain as
its own MCP tools.

You control Acorn with native apps for Mac and iPhone.

## Parts

| Part | Where | What it is |
|---|---|---|
| Server | `server/` | One Go program, `acorn`. Runs the bots, stores everything in one SQLite file. |
| Apps | `apple/` | SwiftUI apps for macOS and iOS. |
| Voice and Mac control | `apple/AcornModules/` | On-device voice conversation and the Mac computer-use executor. |
| Install | `deploy/`, `tools/` | The installers, Docker, a cloud config, and the scripts that make a release. |

## Start

1. **Server.** On a computer that stays on (Linux or Mac):

   ```bash
   curl -fsSL https://github.com/AC40/acorn-app/releases/latest/download/install.sh | bash
   ```

   On a rented server, run it as root (`| sudo bash`). It then gets a name and a certificate too. More: [Run your own server](docs/SELF-HOSTING.md)

2. **Mac app** (macOS 26):

   ```bash
   curl -fsSL https://github.com/AC40/acorn-app/releases/latest/download/install-mac-app.sh | bash
   ```

   Or download the file and open it as [this guide](docs/MAC.md) shows.

3. **Connect.** Type the address and the code that the server shows, choose a brain (sign in to a subscription, or paste an API key), and create your first bot.

4. **iPhone app** (iOS 26): on the Mac, open **Settings › iPhone**. Acorn installs itself on your iPhone with your own free Apple account. More: [Acorn on your iPhone](docs/IPHONE.md)

`acorn update` on the server and **Settings › About** on the Mac install new versions. To run Acorn for friends or customers, read [Run Acorn for other people](docs/HOSTING.md).

## What bots can do

- **Memory**: bots save and search facts. Core memories are always in their
  instructions. You can read and edit memory in the bot's settings.
- **Routines**: "every 4 hours", "weekdays at 8:00" or a cron expression.
  Bots create routines from chat; you see and run them under Routines.
- **Bot to bot**: a bot can message another bot and get the answer back. A
  bot with the "manage bots" permission can create, change and delete
  other bots.
- **Connections**: any MCP server, from the catalog (Kernel, Playwright,
  GitHub, Notion, Linear, email over IMAP, and more) or your own. Sign-in
  with OAuth works from the app.
- **Secrets**: save passwords and keys in the vault. Bots write
  `{{secret:NAME}}` where the value is needed; Acorn fills it in just before
  the call and removes it from every result. In the shell, bots use
  `acorn secret run --env VAR=NAME -- command`. With the balanced and careful
  presets, every use of a secret asks first (or follows a rule); "Always
  allow" covers only the same secrets (and command).
- **Approvals**: choose a preset (autonomous, balanced, careful) and add
  rules such as "always allow `ls *`" or "always ask before sending email".
  Requests appear as cards in the thread, in the Inbox and in the menu bar.
- **Your Mac**: turn on **Settings › This Mac › Let bots use this Mac** and
  give a bot the computer permission. The bot can then take screenshots,
  click, type, open apps and run commands on your Mac. A panel shows what it
  does, and a Stop button (or holding Esc) stops it at once.
  **Background mode** lets a bot work inside one app while you keep using
  your Mac: it reads the app's window, presses buttons and fills in fields
  through Accessibility, and screenshots single windows, without moving your
  pointer or bringing anything to the front. macOS asks you once for
  Accessibility and Screen Recording for Acorn.
- **Meetings**: Acorn records calls, writes down who said what, and a bot
  writes the notes: a summary, decisions and who does what. See
  [Meetings](#meetings).
- **Voice**: tap the voice button in a thread and talk. Speech recognition
  runs on your device; the bot answers aloud.

## Meetings

There are three ways to get a call into Acorn. All of them end in the same
place, **Meetings**: the sound to play, the transcript, the notes, and a
search over everything that was ever said.

- **Send a bot into the call** (Google Meet, Microsoft Teams, Webex, Zoom).
  Paste the link, or tap **Send bot** beside a call from your calendar. The
  bot comes in as a guest with a name such as "Ada · notetaker", so the host
  may have to let it in. You can ask it "What did I miss?" while the call
  runs. **Join calendar meetings** in the settings sends it to every call; it
  is off until you turn it on.
- **Record on your device.** The Mac records the sound of any call app
  and your microphone, without a guest in the call. This also works for
  Cal.com Video, Slack and calls in a browser. The iPhone records a talk in
  the room.
- **Add a file**: any sound file, or the recordings of your Cal.com account.

Set it up once in **Settings › Meetings**:

1. **Joining calls** needs a program beside Acorn. Tap **Set Up**, or run
   `acorn meetings setup` on the server (with `sudo` when you installed
   Acorn as root; the button cannot do it there). It needs Docker, an x86-64 Linux
   server, about 5 GB of disk space and 2 to 4 GB of memory for each call at
   the same time. The first setup takes 10 to 20 minutes. The program is
   [Attendee](https://github.com/attendee-labs/attendee) (Elastic License
   2.0); it runs only on your server. If you have an Attendee already,
   connect it with its address and key instead.
2. **Transcripts** are best with an ElevenLabs key (**Settings › Voice**).
   Without one, Acorn uses the captions of the call or what your Mac hears.
3. **Zoom** lets a bot in only with the keys of your own Zoom app. The
   settings show the steps.
4. **Calendar**: allow the calendar in **Apple Data**, or paste a calendar
   address (ICS) from Google or Outlook.

Recordings stay in `~/.acorn/meetings` until you delete them. They are large
(about 85 MB an hour), so backups leave them out unless you turn that on. In
many places you must tell people that you record a call: that is up to you.

| Command | What it does |
|---|---|
| `acorn meetings setup --seats 3` | Sets it up, or changes how many calls it can join at the same time. |
| `acorn meetings status` | Shows version, seats and calls that wait. |
| `acorn meetings remove` | Removes it. Your recordings stay. It says no while a bot is in a call, or while a recording was not fetched yet (`--force` does it anyway). |

## Safety

- Bots run on the server inside a bubblewrap sandbox (Linux). The system is
  read-only for them; they write only to their own folder, the shared
  folder and private temp folders. They cannot read Acorn's database, the
  master key, other bots' files or other bots' chat sessions. Without
  bubblewrap, Acorn warns you.
- Bots do not see the home folder of the user that runs the server (SSH
  keys, settings and tokens of other tools). Only the programs installed
  there stay readable. To show more of it, start the server with
  `ACORN_SANDBOX_HOME_ALLOW=path1:path2`; to show all of it, with
  `ACORN_SANDBOX_HOME=show`.
- Bots share one sign-in per agent (for example Claude), but not your own
  settings: your personal CLAUDE.md, hooks and plugins don't reach them.
- A bot that creates bots can give them at most its own rights.
- The "Network" permission blocks web fetch tools. A bot that may run
  commands can still reach the network from its shell.
- Secret values never go to the model. Scrubbing is a strong guard against
  accidental leaks, not a guarantee against a hostile model.
- Every app connection is paired and can be revoked in Settings.

## Look and keys

- Three themes under Settings › Appearance: Acorn (warm), Quiet (greys) and
  Glass (your system accent colour; on the Mac the desktop shows through the
  window). Each has a light and a dark side.
- The thread shows as much of a bot's work as you want: every tool call, one
  line per group, or nothing; the same for the bot's thinking and for the
  line after each answer.
- On the Mac everything has a key. ⌘K opens the command palette, ⌘/ lists
  every shortcut.

## Logos

The logos of agents, model makers and services in `apple/AcornKit/Sources/AcornUI/Resources/Logos`
are made by `apple/Tools/make-logos.mjs` from three sources: the
[ACP registry](https://agentclientprotocol.com) (agent icons),
[lobe-icons](https://github.com/lobehub/lobe-icons) (MIT) and
[simple-icons](https://github.com/simple-icons/simple-icons) (CC0). The marks
belong to their owners; Acorn shows them only to name the product you chose.

## License

Acorn is free software under the [GNU Affero General Public License, version 3](LICENSE). Copyright (C) 2026 Aaron Richter.

You may use, change and share it. If you change Acorn and let other people use your version, also over the internet, you must offer them its source code under the same license. The code of others in Acorn keeps its own license: [THIRD-PARTY.txt](THIRD-PARTY.txt).

Found a security problem? Please report it [in private](SECURITY.md).

## Develop

```bash
cd server && go test ./...            # server tests
cd server && go run ./cmd/acorn serve --data /tmp/acorn-dev
cd apple && xcodegen generate         # the Xcode project; put your team in project.yml
cd apple/AcornKit && swift test       # app tests
tools/release.sh server 0.2.0         # the files of a release, in dist/
```

The apps need Xcode 26 and [XcodeGen](https://github.com/yonaskolb/XcodeGen). [docs/PROTOCOL.md](docs/PROTOCOL.md) describes the API between the apps and the server.

Acorn asks the release page for its newest version number once a day (the Mac app; you can turn it off) and at night (servers with automatic updates). It sends nothing else about you, and there is no other telemetry.
