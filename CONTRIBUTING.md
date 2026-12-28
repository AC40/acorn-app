# Contributing to Acorn

Thanks for looking at the codebase. Acorn is split into a Go server (`server/`) and native SwiftUI apps (`apple/`), linked by a single HTTP + WebSocket contract in [docs/PROTOCOL.md](docs/PROTOCOL.md).

## Prerequisites

**Server**
- Go (see `server/go.mod` for the current version)
- On Linux: `bubblewrap` (`bwrap`) for bot sandboxing
- Optional: Node.js and `uv` (needed by ACP agents and the LiveKit voice worker)

**Apple apps**
- macOS with Xcode 26
- [XcodeGen](https://github.com/yonaskolb/XcodeGen) (`brew install xcodegen`)

## Running Locally

### Server

```bash
cd server
go test ./...
go vet -tags e2e ./e2e/                          # the tests against a live server must at least compile
go run ./cmd/acorn setup --data /tmp/acorn-dev   # once: the key and a pairing code
go run ./cmd/acorn serve --data /tmp/acorn-dev
```

The tests of the voice worker (Python) run with them when `~/.acorn/voice/venv` exists, or with the Python in `ACORN_VOICE_PYTHON`. Without one they are skipped.

For quick throwaway servers without touching `~/.acorn`, use [`tools/testserver.sh`](tools/testserver.sh):

```bash
tools/testserver.sh start 7820
```

For realistic UI testing without spending model tokens, [`tools/breakui.sh`](tools/breakui.sh) spins up pre-seeded scratch servers (`demo`, `empty`, `one`, `office`, `huge`, `worst`).

### Apple apps

1. Set your own `DEVELOPMENT_TEAM` in `apple/project.yml` (a free Apple account works).
2. Generate the Xcode project and run package tests:

```bash
cd apple
xcodegen generate
cd AcornKit && swift test
cd ../AcornModules && swift test
```

   `apple/Tools/test.sh` runs the same AcornKit tests in several programs at a time, which is much faster.

Open `apple/Acorn.xcodeproj` in Xcode to build and run the macOS or iOS targets.

## Comments

The code has almost none. Put a rule into a name, a type or a test. A comment stays only when something outside this repo forces the code to be odd, for example a fault in a library.

`tools/check.sh lint` fails on a new comment. `tools/comments.py --remove FILE` takes it out; `tools/comments.py --allow FILE:LINE "REASON"` is for the rare one that has to stay. It takes one comment at a time and keeps the reason next to it in `tools/comments-allowed.txt`. Say in your pull request which comment you added and why.

To hear about it before each commit, turn on the Git hook once per clone: `git config core.hooksPath tools/hooks`.

## Before You Send a Change

```bash
tools/check.sh
```

It runs the Go tests, the linters and a search for secrets at the same time, on Linux also the tests of the installer and the scripts, and on a Mac the Swift tests. GitHub runs the same script for every pull request.

## Conventions

- **Protocol first.** Any change to endpoints, payloads, WebSocket events, or item types goes into [docs/PROTOCOL.md](docs/PROTOCOL.md) first, then into both `server/` and `apple/`.
- **Server and apps agree.** `apple/AcornKit/Tests/Contract` holds what the real API answers. When you change an answer on purpose, write the files anew with `cd server && go test ./internal/api -run TestContract -update`, then run `swift test --filter ContractTests` in `apple/AcornKit`: it reads them with the types of the apps.
- **Reuse UI components.** The Apple apps enforce shared surfaces, radii, menus, and settings patterns through `DesignSystemTests` and `MenuTests`. Check [docs/DESIGN.md](docs/DESIGN.md) before adding a new screen or setting.
- **No secrets in commits.** Never commit real API keys, tokens, tailnet addresses, or personal data. Test fixtures use synthetic data only.
- **Third-party licenses.** If you update dependencies in `server/go.mod`, regenerate `THIRD-PARTY.txt` with `tools/third-party.sh`.

## Security Reports

If you find a security issue, please don't open a public issue or PR. Follow [SECURITY.md](SECURITY.md) to report it privately.

## License

By contributing to Acorn, you agree that your contributions will be licensed under the [AGPL-3.0](LICENSE).
