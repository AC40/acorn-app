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
| `AcornKit/` | Core Swift package: API client (`AcornKit`), store, models, UI (`AcornUI`), Apple integrations (`AcornApple`), and test fixtures (`AcornFixtures`) |
| [`AcornModules/`](AcornModules/README.md) | Standalone Swift package: Tangram avatars (`AcornTangram`), LiveKit voice (`AcornVoice`), dictation (`AcornSpeech`), call/room recording (`AcornRecorder`), and Mac computer use (`AcornComputer`) |
| `Tests/` | App-level and iOS UI test targets |
| `Tools/` | Build, install, logo generation (`make-logos.mjs`), and off-screen screenshot (`macshots.sh`) scripts |

## Getting Started

1. Install Xcode 26 and XcodeGen (`brew install xcodegen`).
2. Set your own `DEVELOPMENT_TEAM` in [`project.yml`](project.yml) (a free Apple account works).
3. Generate the Xcode project:

```bash
xcodegen generate
```

To include the iPhone Share Sheet and Widgets extensions in the generated project:

```bash
ACORN_IOS_EXTENSIONS=YES xcodegen generate
```

Open `Acorn.xcodeproj` in Xcode to build and run either `Acorn-macOS` or `Acorn-iOS`.

## Tests

```bash
cd AcornKit && swift test
cd ../AcornModules && swift test
```

## UI Conventions

Shared surfaces, corners, menus, and settings layout rules live in [`docs/DESIGN.md`](../docs/DESIGN.md) and are enforced automatically by `DesignSystemTests` and `MenuTests`.
