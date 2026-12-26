# Calls & Meetings

Acorn can capture meetings, transcribe who said what, and have a bot write structured notes—summary, decisions, and action items—all searchable inside **Library › Meetings**.

## Three Ways to Capture a Call

1. **Send a bot into the call** *(Google Meet, Microsoft Teams, Webex, Zoom)*
   Paste a meeting link or click **Send Bot** next to an upcoming calendar event. The bot joins as a guest (for example, *"Clover · notetaker"*), so the host may need to admit it. You can ask the bot *"What did I miss?"* while the meeting is still live. Auto-joining all calendar calls is off by default and can be enabled in **Settings › Meetings**.

2. **Record directly on your device** *(any call app or in-person room)*
   On Mac, Acorn captures both system call audio and your microphone with no guest joining the call—ideal for Cal.com Video, Slack huddles, Discord, FaceTime, or browser calls. On iPhone, Acorn records in-room conversations using the microphone.

3. **Import audio**
   Upload any audio file, or pull recordings directly from your Cal.com account.

All three land in **Meetings** with audio playback, a speaker-labeled transcript, chapters, notes, and actionable follow-ups.

---

## One-Time Setup

Open **Settings › Meetings** in the app:

### 1. Call-joining bot (Attendee)

Sending a bot into remote calls uses [Attendee](https://github.com/attendee-labs/attendee) (Elastic License 2.0), running in isolated Docker containers right beside Acorn on your own server.

- **Requirements:** Linux x86-64, Docker, ~5 GB of free disk space, and 2–4 GB of RAM per concurrent call.
- **Install:** Click **Set Up** in **Settings › Meetings**, or run:
  ```bash
  acorn meetings setup
  ```
  *(Prefix with `sudo` if you installed Acorn as root on a VPS—the in-app button cannot run privileged Docker commands.)*
- First-time setup takes 10–20 minutes while Attendee images build.
- Already running Attendee somewhere else? Enter its URL and API key in **Settings › Meetings** instead.

### 2. Transcription

For the cleanest speaker-diarized transcripts, add an ElevenLabs API key in **Settings › Voice**. OpenAI and your own speech server, which you can choose for voice mode, are not used for meetings: they do not tell who spoke. Without an ElevenLabs key, Acorn falls back to the call platform's captions or on-device speech recognition on your Mac.

### 3. Zoom

Zoom requires credentials from your own Zoom app before a bot can join. **Settings › Meetings** walks through the exact steps to connect it.

### 4. Calendar sync

Enable Apple Calendar in **Settings › Connections** (macOS/iOS), add a calendar account (iCloud, Fastmail, Nextcloud or another CalDAV server) there, or paste an ICS feed URL from Google Calendar or Outlook. Acorn caches the next 7 days on your server so scheduled calls still work while your Mac is asleep.

---

## CLI Reference

| Command | Description |
|---|---|
| `acorn meetings setup --seats 3` | Install Attendee or change how many calls bots can join simultaneously (default: 2). |
| `acorn meetings status` | Show Attendee version, seat usage, and queued calls. |
| `acorn meetings remove` | Remove Attendee containers. Your saved recordings stay intact. Refuses while a call is active or audio is still downloading (pass `--force` to override). |

*(Prefix with `sudo` on root-installed servers.)*

---

## Storage, Privacy & Consent

- **Storage:** Recordings live in `~/.acorn/meetings` (or `/var/lib/acorn/data/meetings` on root installs) until you delete them. Expect ~85 MB per hour of audio. Backups exclude meeting audio by default to stay fast; you can opt in under **Settings › Backup & Storage**.
- **Prompt-injection safety:** Meeting notes are generated in a tool-free session with transcripts fenced as untrusted external data, so nothing someone says on a call can trigger tools or shell commands.
- **Consent:** Recording laws vary by jurisdiction. Informing participants that a call is being recorded is up to you.
