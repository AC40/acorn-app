# Privacy

Your chats, files, memories and secrets are on your own server. This page lists
what the Acorn apps send to the makers of Acorn. The server sends them nothing.

## Feedback

**Help › Send Feedback** on the Mac, **Settings › Send Feedback** on the iPhone.
It is sent only when you press Send, and has these parts:

- the kind (problem, idea, praise) and your text;
- a picture, if you add one. You see it before you send it. Acorn makes a new
  JPEG, without the place or the camera a photo file can contain;
- a name or an address, if you want an answer;
- the versions of Acorn, of the system and of your server, and the kind of
  device (Mac, iPhone, iPad).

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

## Updates

Once a day the app asks GitHub for the number of the newest version. You can turn
that off in **Settings › About**.
