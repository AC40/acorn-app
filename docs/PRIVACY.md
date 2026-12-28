# Privacy

Your chats, files, memories and secrets are on your own server. This page lists
what the Acorn apps send to the makers of Acorn. The server sends them nothing;
for an update it downloads files from GitHub.

## Where the sound of a call goes

A call goes from your device to your own server. The server sends what you say to
the service that writes it down, and the answers to the service that speaks
them. You choose both in **Settings › Voice**:

- **ElevenLabs** (the default) or **OpenAI**: with your own key, under their
  rules for your account.
- **Own server**: any server with OpenAI's audio API, for example
  [Speaches](https://github.com/speaches-ai/speaches) on a computer at home. Then
  no speech company hears the call.

The words go to the model that talks, as in a chat. Transcripts of meetings
always use ElevenLabs. Dictation stays on your device.

## Your voice print

Acorn can learn your voice to tell you from other people in a call. It does
nothing of this until you teach it in **Settings › Voice › Your voice**.

- **What is kept:** 192 numbers that describe your voice, encrypted on your
  server like your keys. They are also in your backups, still encrypted. Your
  server deletes the recording as soon as it has the numbers.
- **Where it goes:** nowhere. Your server does the comparing itself. The numbers
  are in no log, and the apps never get them. The first time, your server
  downloads the free model for this from GitHub (28 MB); nothing about you is
  sent.
- **Other people:** in a call with you, your server also makes such numbers of
  their voices, to tell the first person from the second. They stay in memory
  and are gone when the call ends. In some countries you must ask people first.
- **Delete it:** choose **Forget My Voice** in the same place. Older backups
  keep it until they are deleted.

## Feedback

**Help › Send Feedback** on the Mac, **Settings › Send Feedback** on the iPhone.
It is sent only when you press Send, and has these parts:

| Field | What it is |
|---|---|
| `kind` | problem, idea or praise |
| `text` | what you write |
| `picture` | a picture, if you add one. You see it before you send it. Acorn makes a new JPEG, without the place or the camera a photo file can contain |
| `contact` | a name or an address, if you want an answer |
| `app` | the versions of Acorn, of the system and of your server, and the kind of device (Mac, iPhone, iPad) |
| `diagnostics` | the text below, if you add it |

### Diagnostics

**Save Diagnostics…** in **Settings › Server & Devices** makes a text that helps
to find a fault. It stays with you, unless you add it to a feedback. You see the
whole text before you save it or add it. It has these parts:

- **App:** the versions of Acorn and of the system, the kind of device,
  whether the server answers, and the names of fields in its answers that the app
  could not read (never what stood in them).
- **Server:** its version, its system, and how long it has been running.
- **Checks:** what **Check Server** finds.
- **Features:** which parts of Acorn are on.
- **Counts:** how many bots, messages, routines and so on there are.
- **Log:** the last lines of the log: errors, slow requests, and when bots began
  and ended their work.

The server takes out what is private before it sends the text to the app:
secrets, addresses, names of computers and bots, folders and files, and
everything in quotes. The log has no messages in it. An error of another program
can still hold a word that Acorn does not know, so read the text first.

Without a name it is anonymous. A small relay on Cloudflare
([`feedback/relay.js`](../feedback/relay.js)) puts it into a private GitHub
repository. The relay writes no logs. It uses your internet address for a moment
to stop floods of messages, and does not store it.

## Anonymous numbers

The app asks once, at the end of the first setup. Nothing is sent before you say
yes, and you can change your mind in **Settings › About**. There are no cookies.

At most once a day per device the app reports that it was opened, and which of
these parts you opened: routines, meetings, tasks, pages, skills, voice. Each
report has only these fields:

| Field | Example |
|---|---|
| Random number of this device | made when you say yes, deleted when you say no |
| Random number of this start of the app | |
| Time | 2026-12-24T14:44:08Z |
| What | `Acorn.opened`, or `Acorn.used` with the part, such as `voice` |
| Version and build of Acorn | 0.2.0, 512 |
| System and its version | macOS 26.1 |
| Whether it is a test build | false |

The numbers go to [TelemetryDeck](https://telemetrydeck.com), a German service.
It says that it scrambles the random number again and
[never stores internet addresses](https://telemetrydeck.com/faq/analytics-data-privacy/).

An app that you build yourself has no numbers and does not ask, unless you set
`ACORN_TELEMETRY_APP` and `ACORN_TELEMETRY_NAMESPACE`.

## Notifications through ntfy

Off until you turn it on in **Settings › Notifications › ntfy**. Then your own
Acorn server sends each notification to the ntfy server you chose, by default
the public ntfy.sh. A message has the name of the bot and the kind of news
("Clover needs your approval"), and an `acorn://` link. What the news is about is
in it only when you turn on **Full text in ntfy**. Everybody who knows your topic
can read the messages, and so can whoever runs the ntfy server.

## Telegram and Slack

Only when you add one in **Settings › Channels**. Then what you write to the bot
there, its answers, approval cards and notifications go through that service,
and it keeps them under its own rules. In Slack the owners of the workspace may
be able to read them too. Secrets are never asked for or taken there.

## Updates

The Mac app asks GitHub for the number of the newest version every hour, and the
iPhone app when you open it, at most every 15 minutes. You can turn that off on the
Mac in **Settings › About**. The server asks when you press
**Look Now** or **Update** in **Settings › Server & Devices**, when you run
`acorn update`, every six hours while **Update automatically** is on, and at most once an hour
while a Mac app with another choice of **Nightly versions** is open. With
**Nightly versions** on, they also ask GitHub for the number of the newest nightly
version.

Once a day your server loads the public list of model prices from
`https://models.dev/api.json`. It needs it to say what a model costs and how much
text the model can read. The request is the same for everybody: the list as a
whole, without your name, your models or anything about your server. The site sees
the internet address of the server, as every site does. You can turn that off in
**Settings › About** ("New prices every day"); then Acorn uses the prices it came with.

## Web search

A bot with an API key can search the web. The words it searches for go to the
provider of its model (Anthropic, OpenAI, OpenRouter or Google), which already
gets the chat. If that provider has no search, or its search fails, they go to
[Brave Search](https://brave.com/search/api/), but only when you saved a key
named `BRAVE_API_KEY` and the bot may use it. Without the **Network** ability a
bot cannot search.
