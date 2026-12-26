# Languages of the apps

The Mac app, the iPhone app, the widgets and the share sheet speak English and German. They follow the language of the device, or the one you set for Acorn alone (macOS: System Settings › General › Language & Region › Applications; iOS: Settings › Apps › Acorn › Language). With every other language they are in English.

The texts are in three files in [`apple/Apps/Texts`](../apple/Apps/Texts):

| File | What it holds |
|---|---|
| `Localizable.xcstrings` | All texts of the apps |
| `InfoPlist.xcstrings` | The questions of the system, for example why Acorn wants the microphone. The English ones come from `project.yml` |
| `AppShortcuts.xcstrings` | What people say to Siri |

The English text is the key. A text without a translation shows in English.

[`apple/Tools/texts.py`](../apple/Tools/texts.py) reads the Swift files and these three files and finds what does not fit together. It needs only Python, no Mac. `tools/check.sh lint` runs it.

## Add or change a text

1. Write the text in English in the Swift code.
   - In SwiftUI, a literal is looked up by itself: `Text("Try again")`, `Button("Save")`, `.help("Close")`.
   - Everywhere else, write `String(localized: "Try again")`: for a `String` in a model, an error, or a value that you give to a function.
   - A name kept as a `LocalizedStringResource` becomes a `String` with `name.text`, never with `String(localized: name)`: that reads the whole file of texts each time.
   - `Text(isOn ? "On" : name)` and `"A" + "B"` are not looked up. Write `String(localized:)` around each text.
2. Run `apple/Tools/texts.py add`. It writes an empty entry for each new text and takes out those that nothing uses.
3. Translate: `apple/Tools/texts.py todo de > new.json`, fill in the empty strings, then `apple/Tools/texts.py fill de new.json`. Xcode can edit the files too.
4. Run `apple/Tools/texts.py`. It must say that all texts are there.

Rules for the code:

- **Whole sentences.** Never put a sentence together from pieces: other languages have another order. Write one text for each case.
- **One and many are two texts:** `n == 1 ? String(localized: "1 file") : String(localized: "\(n) files")`. For a language with more forms, `fill` also takes `{"one": "…", "few": "…", "other": "…"}`.
- **Lists, dates, amounts and sizes** come from formatters: `names.allOf` ("Ana, Ben and Cy"), `date.formatted(…)`. Numbers in texts get separators. For a port or a code, write `\(String(port))`.
- **One English word with two meanings** needs a key that says which one: `String(localized: "Memory (RAM)", defaultValue: "Memory")`.
- **Names stay as they are.** Never look up a text that comes from a person, a bot or the server.
- **What is stored, compared, or sent to the server or to a bot stays in English.** Write the text without a lookup and add a line to [`apple/Tools/texts-english.txt`](../apple/Tools/texts-english.txt), or end the line of code with `// stays English`.
- Words for the search in Settings and in ⌘K are texts too. The English words always work as well.

The Swift compiler knows for sure whether a number is `%lld` or a text is `%@`; the script guesses. After a build with `SWIFT_EMIT_LOC_STRINGS=YES`, `apple/Tools/texts.py compiled <folder of the build>` puts the right ones into the catalog and prints them. Build both apps before, so that no key is missing.

## Add a language

1. `apple/Tools/texts.py todo fr > fr.json` prints every text as `"English": ""`.
2. Translate the file. Keep `%@`, `%lld`, `${bot}`, `**bold**` and the addresses of links. When the order changes, write numbers: `"%2$@ of %1$@"`.
3. `apple/Tools/texts.py fill fr fr.json`. From now on the check wants every text in this language too.
4. Add the language to the three lists `CFBundleLocalizations` in [`apple/project.yml`](../apple/project.yml).
5. Look at the narrow places on an iPhone: tabs, buttons, chips. A shorter word is better than a new layout.

No code is needed. One extra is by hand: `ScheduleWords.swift` holds the words for times ("jeden Montag um 9") that `/routine` understands while you type. Without a list for the language, you pick the time in the next step.

## German

"Du", not "Sie", in short and natural sentences. The words of Apple: Einstellungen, Mitteilungen, Ablage, Sichern, Einsetzen, Widerrufen. "…" has a space before it, quotes are „…“. Bot, Chat, Token and Skill stay.

| English | German |
|---|---|
| approval, Allow, Deny | Freigabe, Erlauben, Ablehnen |
| brain | Gehirn |
| memory (of a bot), one memory | Gedächtnis, Erinnerung |
| secret, vault | Geheimnis, Tresor |
| meeting, call, talk | Besprechung, Anruf, Gespräch |
| Inbox, Library | Eingang, Mediathek |
| Chief of Staff | Büroleitung |
| tool, tool call | Werkzeug, Werkzeugaufruf |
| turn, session, compact | Durchgang, Sitzung, komprimieren |
| page, routine, connection | Seite, Routine, Verbindung |

## What is not translated

- Everything the server writes: errors, notes in a chat, the names of tools in the steps of a bot, the checks of the server, the texts in Telegram, Slack, email and ntfy.
- What bots write. They answer in the language you write to them.
- The release notes in What's New, the documentation, the diagnostics, and the bots of the demo.
- Names of files that Acorn makes, such as "Pasted Text.txt" and "Screenshot …".
- Names of products, and the names of buttons on the English pages of Slack, GitHub, Linear and Zoho.
