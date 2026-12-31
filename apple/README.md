# Acorn Apple Apps

Native SwiftUI apps for **macOS 26** and **iOS 26**, built with Swift 6 and [XcodeGen](https://github.com/yonaskolb/XcodeGen).

## Structure

| Path | What it is |
|---|---|
| `Apps/macOS/` | macOS app entry point, menu bar, window management, entitlements |
| `Apps/iOS/` | iOS app entry point and iPhone/iPad navigation |
| `Apps/Share/` | Share Sheet extension |
| `Apps/Widgets/` | Home Screen / Lock Screen widgets and Live Activities |
| `Apps/Shared/` | Shared assets and app icons |
| [`Apps/Texts/`](../docs/TRANSLATING.md) | The texts of the apps in every language |
| `AcornKit/` | Core Swift package: API client (`AcornKit`), store, models, UI (`AcornUI`), Apple integrations (`AcornApple`), and test fixtures (`AcornFixtures`) |
| [`AcornModules/`](AcornModules/README.md) | Standalone Swift package: the JSON type (`AcornWire`), Tangram avatars (`AcornTangram`), LiveKit voice (`AcornVoice`), dictation (`AcornSpeech`), call/room recording (`AcornRecorder`), and Mac computer use (`AcornComputer`) |
| `Tests/` | App-level and iOS UI test targets |
| `Tools/` | Build, install, logo generation (`make-logos.mjs`), the data of the demo (`make-demo.py`), the check of the translations (`texts.py`), and off-screen screenshot (`macshots.sh`) scripts |

## Getting Started

1. Install Xcode 26 and XcodeGen (`brew install xcodegen`).
2. Set your own `DEVELOPMENT_TEAM` in [`project.yml`](project.yml) (a free Apple account works).
3. Generate the Xcode project:

```bash
cp -R ../docs/releases Apps/Shared/ReleaseNotes   # "What's New" in the app
xcodegen generate
```

To include the iPhone Share Sheet and Widgets extensions in the generated project:

```bash
ACORN_IOS_EXTENSIONS=YES xcodegen generate
```

Open `Acorn.xcodeproj` in Xcode to build and run either `Acorn-macOS` or `Acorn-iOS`.

## Answers of the server

The app and the server are updated at different times. So a field marked `@Lenient` takes its default when it is missing, a word an `OpenEnum` does not know becomes its unknown case, and a list keeps the elements that can be read. All other fields are needed: without one of them the thing is dropped from its list, or the answer is an error the user sees. What could not be read is told once, by the name of its field and without its value, in the log (subsystem `com.acorn.kit`, category `reading`) and in the text of **Save Diagnostics…**. The rule stands in one place, `AcornKit/Sources/AcornKit/Coding.swift`; no type does this by itself with `try?`.

## Tests

```bash
Tools/test.sh                      # all tests of AcornKit, with pictures of the screens in /tmp/acorn-snapshots
Tools/test.sh --complete           # also AcornModules, and a skipped test is a failure; tools/ship.sh runs this before it publishes
cd AcornModules && swift test
```

`--complete` names six tests that it does not count: three need a live server with bots (`SystemLiveTests`), three need a program that runs in German.

`swift test` in `AcornKit` works too, but leaves out the pictures for the eye: they are drawn only when `ACORN_SNAPSHOT_DIR` names their folder. It also leaves out the two checks below: they change the theme and the text size, so `test.sh` gives each of them a program of its own.

### Accepted pictures

`AcornKit/Tests/AcornUISnapshotTests/Accepted` holds pictures of the shared parts and main screens, in all three themes, light and dark. `test.sh` compares them with what the app draws. Soft edges may differ; a moved row, another color or a cut text fails with the name of the picture.

```bash
Tools/pictures.sh                  # compare only the pictures
Tools/pictures.sh accept           # take what the app draws now as right
```

For each difference, `build/snapshots/macos/differences` gets a file with accepted, new and difference side by side (`test.sh` writes to `/tmp/acorn-snapshots`). After a change that is meant, run `accept`, look at these files, and commit the new pictures with the change. A new screen is one line in `AcceptedPictures.swift`.

Text and controls look different in each version of macOS. `Accepted/machine.txt` says where the pictures were accepted; on another version nothing is compared, and the run says so. Then run `accept` once on a commit that is known to look right.

### Accessibility

- `AccessibilityChecks` walks through what VoiceOver finds on the main screens of the Mac: every control has a name that is not the name of a symbol, neighbors do not share a name, everything has a role and a size, and nothing sticks out with the largest text at 400 points.
- `ThemeContrastTests` calculates the contrast of text and signs in every theme (WCAG AA).
- `AccessibilitySourceTests` finds taps that VoiceOver does not know, and buttons that are hidden from it.
- `AccessibilityUITests` checks the iPhone's screens, also for 44 points per control. It runs the demo in the simulator, needs some minutes, and is not part of `test.sh`. The build must be signed (`-` is enough), or the app cannot read its keychain:

```bash
xcodebuild test -project Acorn.xcodeproj -scheme Acorn-iOS -destination 'platform=iOS Simulator,name=iPhone 17' \
  -only-testing:AcornIOSUITests/AccessibilityUITests CODE_SIGN_IDENTITY=- CODE_SIGN_STYLE=Manual DEVELOPMENT_TEAM=
```

A control drawn smaller than 44 points gets `.fingerSized()` in its label (the button styles have it), a menu `.fingerMenu()`, and the box around a text field `.typesWhenTapped()`. They change nothing on the Mac.

The checks of `AcornKit` have short lists of known exceptions with a reason. A list may only get shorter: an exception that is no longer needed fails, too. `AccessibilityUITests` has no exceptions.

## UI Conventions

`DesignSystemTests` and `MenuTests` hold the rules for shared surfaces, corners, menus, and settings. The parts are in `AcornKit/Sources/AcornUI/Design`.
