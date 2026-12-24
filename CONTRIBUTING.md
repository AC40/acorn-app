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
go run ./cmd/acorn serve --data /tmp/acorn-dev
```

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

Open `apple/Acorn.xcodeproj` in Xcode to build and run the macOS or iOS targets.

## Conventions

- **Protocol first.** Any change to endpoints, payloads, WebSocket events, or item types goes into [docs/PROTOCOL.md](docs/PROTOCOL.md) first, then into both `server/` and `apple/`.
- **Reuse UI components.** The Apple apps enforce shared surfaces, radii, menus, and settings patterns through `DesignSystemTests` and `MenuTests`. Check [docs/DESIGN.md](docs/DESIGN.md) before adding a new screen or setting.
- **No secrets in commits.** Never commit real API keys, tokens, tailnet addresses, or personal data. Test fixtures use synthetic data only.
- **Third-party licenses.** If you update dependencies in `server/go.mod`, regenerate `THIRD-PARTY.txt` with `tools/third-party.sh`.

## Security Reports

If you find a security issue, please don't open a public issue or PR. Follow [SECURITY.md](SECURITY.md) to report it privately.

## License

By contributing to Acorn, you agree that your contributions will be licensed under the [AGPL-3.0](LICENSE).
