# AcornModules

A standalone Swift package with libraries for the Acorn apps. It does
not depend on AcornKit. Deployment: iOS 26, macOS 26. Swift 6 language mode.

| Library | Platforms | What it is |
|---|---|---|
| `AcornWire` | iOS, macOS | Any JSON value (`JSONValue`): the params and results of computer actions, and the free-form fields of AcornKit. And the rule of what is a block of code in Markdown (`CodeFence`). Both are as on the server. |
| `AcornTangram` | iOS, macOS | The bots' avatars: seven tiles on springs (`TangramView`). Cost and pictures: `swift run -c release TangramBench`. |
| `AcornBlob` | iOS, macOS | The text size. The name is from the time of the blob avatars. |
| `AcornVoice` | iOS, macOS | Voice mode on LiveKit (`VoiceSession`) and the full-screen `VoiceModeView`. |
| `AcornSpeech` | iOS, macOS | Dictation, reading aloud, microphones and speakers. |
| `AcornRecorder` | iOS, macOS | Records calls (Mac) and talks in a room, with a live transcript (`MeetingRecorder`, `CallWatcher`). |
| `AcornComputer` | macOS | "Let bots use this Mac": `ComputerExecutor`, `ComputerSafety`, `ComputerPermissions`, overlay. |

## Add it to the app

In `apple/project.yml` (XcodeGen):

```yaml
packages:
  AcornModules:
    path: AcornModules
targets:
  Acorn-macOS:
    dependencies:
      - package: AcornModules
        product: AcornVoice
      - package: AcornModules
        product: AcornComputer
  Acorn-iOS:
    dependencies:
      - package: AcornModules
        product: AcornVoice
```

`AcornBlob` and `AcornTangram` come along with both. AcornKit uses them too.

## Info.plist keys and entitlements

| Key | iOS | macOS | Why |
|---|---|---|---|
| `NSMicrophoneUsageDescription` | yes | yes | Voice mode. Example: "Acorn listens while voice mode is on." |
| `NSAudioCaptureUsageDescription` | – | yes | The sound of a call (AcornRecorder). Without it macOS gives only silence and never asks. |
| `NSAppleEventsUsageDescription` | – | yes | AppleScript actions from bots. Without it macOS refuses Apple events (-1743). |
| Entitlement `com.apple.security.device.audio-input` | – | yes (hardened runtime) | Microphone with the hardened runtime. |
| Entitlement `com.apple.security.automation.apple-events` | – | yes (hardened runtime) | Apple events with the hardened runtime. |
| `UIBackgroundModes: [audio]` | yes | – | A meeting is recorded while the iPhone is locked; voice mode goes on in the background. |

The macOS app **must not be sandboxed** if it offers computer use: posting
input events, AppleScript to any app and running shell commands are not
possible in the App Sandbox. Screen Recording and Accessibility need no
plist keys; they are granted in System Settings (see `ComputerPermissions`).

## AcornTangram

`TangramView` draws outside SwiftUI, into a Core Animation layer of its own.

- At rest it is a still picture.
- When the state changes, the tiles fly live for about a second.
- While a bot works, Core Animation plays a film that was drawn ahead. The app
  does nothing for its frames. A film over 17 MB (large avatars) is drawn live
  instead, at 30 frames a second, and rests when its window is not in use.

Share of one core on the user's MacBook, release build, 2026-12-23:

| Case | Core |
|---|---|
| 40 bots at rest | 0.04 to 0.09% |
| 8 bots work, 30 pt | 0.05% |
| 1 bot works, 104 pt | 0.05% as a film, 6% live |
| The editor's bot, 132 pt, while open | 12 to 13% |
| 8 bots change at once, for about a second | 22 to 23% |

`swift run -c release TangramBench` measures it again. Not in these figures: the
work of the system's WindowServer, and the iPhone.

## AcornVoice

Voice mode talks to a LiveKit room. The Acorn server makes the room and a
token; its voice worker hears the user (ElevenLabs Scribe), sends each turn
to the bot as a voice message, and speaks the reply (ElevenLabs). The app
only sends microphone audio and plays the worker's audio. See
`docs/PROTOCOL.md`, section Voice.

```swift
import AcornVoice

let connection = VoiceConnection(
    join: {                                              // POST /api/threads/{id}/voice
        let j = try await api.startVoice(thread: bot.threadId)
        return .init(url: j.url, token: j.token)
    },
    transcribe: { url in                                 // POST /api/voice/transcribe
        try await api.transcribe(fileName: url.lastPathComponent, data: Data(contentsOf: url))
    })
let session = VoiceSession(connection: connection)

VoiceModeView(session: session, botName: bot.name,
              colors: bot.avatar.colors.compactMap(Color.init(hex:)), seed: bot.avatar.seed) {
    dismiss()
}
```

- `VoiceModeView` starts the session on appear and stops it on disappear.
  Present it full screen (iOS `fullScreenCover`, macOS a window or sheet).
- On Mac: Space interrupts the bot (push to talk: hold it while you talk), M mutes, Esc ends.
- Hands-free: the worker decides when the user is done (Scribe's turn
  prediction). Speaking while the bot talks interrupts it; a cough or a short
  noise does not (the reply goes on after a false interruption).
- Push to talk: `beginTalking()` / `endTalking()` (RPC `acorn.ptt.start` /
  `acorn.ptt.end`). `interrupt()` stops the bot at once (`acorn.interrupt`).
- `session.send(voiceMemo: url)` writes an audio file down on the server and
  sends the text into the room (`lk.chat`); the bot answers it aloud.
- The state (`listening`, `thinking`, `speaking`) comes from the worker's
  `lk.agent.state` attribute; `statusDetail` shows what the bot is doing (a
  tool) from `acorn.activity`.
- Live captions come from the room's transcription streams
  (`lk.transcription`): the user's words while they speak, the bot's words in
  step with its voice.
- On iPhone, `VoiceSession(connection:name:phone: .system)` makes the call one
  of the phone (CallKit): `PhoneCall` is the logic, `SystemCalls` is CallKit
  and LiveKit's sound. The app needs `voip` in `UIBackgroundModes`. If the
  system refuses or gives no sound, the call goes on inside the app.
- Errors are `VoiceError` with `errorDescription`, `recoverySuggestion`,
  `settingsURL` and `settingsButtonTitle`, written for people.

## AcornRecorder

Records a call on the Mac (the sound of the other people and the microphone,
in step) or a talk in a room (the microphone), writes down live what is said,
and gives .m4a files for `PUT /api/meetings/{id}/audio/{part}`. It does not
know the server. Sources: `mac` and `room`.

```swift
import AcornRecorder

let recorder = MeetingRecorder()                 // one for the app, @MainActor @Observable
Task { for await e in recorder.events() {        // before start
    switch e {
    case .state(let s): …                        // idle, askingPermission, recording, paused(why), finishing, failed(problem)
    case .segments(let lines): …                 // POST /segments; same key = replaces; text "" = take the line away
    case .notice(let n): …                       // words for the user, n.hint, n.settingsURL
    case .noticeOver(let kind): …
    case .finished(let files): …                 // also when it stopped by itself (disk full)
    }
} }
try await recorder.start(RecordingRequest(id: meeting.id, kind: .call(.app("us.zoom.xos"))))
await recorder.pause(); try await recorder.resume()
let files = try await recorder.stop()            // parts [.mix, .me, .others], durationMs
recorder.remove(files.id)                        // only when the server has every part
```

- `kind`: `.call(.app(bundleId))` hears one app with its helpers, `.call(.everything)`
  every app but Acorn, `.room` only the microphone (one part, `mix`; its lines
  have the speaker `others`).
- For the UI: `state`, `elapsed` (without pauses; read it with a timer),
  `levels.me` / `levels.others` (0…1, ten times a second, not observed), `notices`,
  `segments`.
- **At the start of the app** look at `recorder.unfinished()`. `isFinished == false`:
  Acorn was closed in the middle; `try await recorder.finish(id)` makes the
  files. `true`: they still wait to be sent (`finish(id)` gives them again).
- A call on the Mac: `let watcher = CallWatcher(); watcher.start()`, then
  `for await e in watcher.events()`: `.started(DetectedCall(app, name, isBrowser))`,
  `.ended(…)`. Offer to take notes, and pass `app` on to `.call(.app(…))`. It needs no
  permission. Dictation tools, recorders and Acorn never count.
- Permissions: `RecorderPermissions.microphoneNow`, `.systemSoundNow` (no question),
  `microphone(ask:)`, `systemSound(ask:)` and the
  links to System Settings. `start` asks by itself. Without the permission for the
  sound it records the microphone and says so (`soundRefused`).
- Language: `RecordingRequest.language`, else the device's, else English.
  Without Apple's model for it there is no live transcript; the recording is the same.
- iPhone: call `stop()` or `pause()` yourself when a bot is to speak; the
  recorder sets the audio session (`playAndRecord`, mixes with others) and
  gives it back at `stop`.
- `ACORN_RECORDER_STANDIN=<json>` (`RecorderStandIn`: `me`, `others`, `drift`, `speed`,
  `permission`, `silent`, `free`, `loops`) plays files instead of the devices, for
  UI tests and pictures of the app. Its time waits for the files on a busy computer.

How it works: both devices put time stamps of the same clock (the host's) on
their sound. `Track` puts each piece at its place, closes drift by playing at
most 0.2 % faster or slower, and fills gaps with silence. All parts are written
at the same time as ADTS (AAC packets, append only), so a crash costs about a
second. At the end `M4AFile` puts the same packets into an .m4a with the index
at the front; nothing is packed again. An hour needs about 90 MB for the three
parts. Real runs without devices: `swift run RecorderCheck` (see
`Tools/RecorderCheck/main.swift`).

## AcornComputer (macOS)

```swift
import AcornComputer

let safety = ComputerSafety(isEnabled: settings.letBotsUseThisMac)
safety.appearance = { botId, name in
    store.bot(botId).map { ComputerBotAppearance(name: $0.name, colors: $0.avatar.colors.compactMap(Color.init(hex:)), seed: $0.avatar.seed) }
}
safety.onStop = { botIds in Task { await store.stopComputerUse(by: botIds) } }
safety.onCapabilitiesChanged = { store.setComputerCapabilities(…executor.capabilities()…) }
let executor = ComputerExecutor(safety: safety)

// A `computer.request`: run it in a Task; `computer.cancel` cancels that Task.
let result = try await executor.perform(action: request.action, params: request.params, botId: bot.id, botName: bot.name)
```

- `perform(action:params:)` implements every action in PROTOCOL.md:
  `screenshot, click, move, drag, type, key, scroll, open, shell, applescript,
  read_file, write_file, list_apps, frontmost, ui_tree, ui_press, ui_set_value,
  window_screenshot`. `ComputerCommand` reads and checks the parameters.
- The input actions and the `ui_…` actions refuse the windows of Acorn itself: a bot must not
  answer its own questions or change its own limits. `allowsOwnProcess: true` is for the check
  tools, which act on a window of their own.
- Screenshot: main display via ScreenCaptureKit, long edge ≤ 1568 px, PNG.
  Result `{imageBase64, width, height, scale, displayWidth, displayHeight}`;
  `scale` = screenshot pixels per screen point. Coordinates in `click`,
  `move`, `drag`, `scroll` are pixels of that screenshot (`ScreenGeometry`
  converts them). Acorn's own overlay windows are excluded.
- `shell`: `/bin/zsh -lc`, in its own process group, timeout
  (`timeoutSeconds`, default 60, max 600) kills the whole group, 256 KB cap
  per stream. What a command leaves running (`server &`) lives on, as in a terminal. Result `{exitCode, stdout, stderr, timedOut}`.
- `applescript`: runs in an `osascript` child process (off the main thread,
  with timeout, killable by Stop). `{script, language?: "javascript", timeoutSeconds?}` → `{output}`.
- Files: `read_file` ≤ 10 MB, `write_file` ≤ 25 MB (creates folders, atomic).
  Relative paths are relative to the home folder.
- Errors are `ComputerError {code, message, hint}`; `responseText` is what the bot reads.

Safety (`ComputerSafety`, observable, main actor):

- `isEnabled` is the global kill switch ("Let bots use this Mac").
- `stopAll()` (Stop button, or Esc held 1 s) cancels running actions, kills
  their processes, calls `onStop`, and refuses requests for
  30 s or until `resume()`.
- `log` keeps the last 300 actions (`ComputerLogEntry`; typed text is never
  logged, only its length). Also in the unified log (`app.acorn.computer`).
- While a bot acts, a floating non-activating panel ("Nova is using your
  Mac", last action, Stop, Esc-hold progress) and a soft glow around every
  screen are shown; they hide 6 s after the last action. Turn off with
  `showsIndicator = false`.
- `allowedActions` lets the user turn off `shell` or `applescript`.

Permissions (`ComputerPermissions`): `screenRecording`, `accessibility`,
`requestScreenRecording()`, `requestAccessibility()`,
`openSettings(.screenRecording | .accessibility)`.

## Tests

```sh
swift test                       # macOS, needs Xcode 26
ACORN_RENDER_DIR=/tmp/renders swift test --filter Snapshot   # also writes PNGs of the views
```

The tests never move the mouse, press keys, open apps, play sound or show
windows. Voice tests make speech files with `say -o` and recognize them on
device.
