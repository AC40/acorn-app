# Acorn Server

Single-binary Go server (`acorn`) that runs bots, manages SQLite state, enforces approvals and sandboxing, and speaks the HTTP + WebSocket protocol documented in [`docs/PROTOCOL.md`](../docs/PROTOCOL.md).

## Running & Testing

```bash
go test ./...
go run ./cmd/acorn setup --data /tmp/acorn-dev   # once: the key and a pairing code
go run ./cmd/acorn serve --data /tmp/acorn-dev
```

For quick isolated instances during development, use [`../tools/testserver.sh`](../tools/testserver.sh).

## CLI Subcommands

| Command | Description |
|---|---|
| `acorn setup` | Initialize data directory, master key, and initial pairing code |
| `acorn serve` | Start the HTTP/WebSocket server (`--data`, `--addr`) |
| `acorn pair` | Print a 6-digit pairing code and QR code (or `--link 72h` for a one-time link) |
| `acorn backup` | Create a full backup archive (`--list` shows existing backups) |
| `acorn restore <file>` | Restore a backup archive |
| `acorn update` | Update to the latest release with automatic backup and rollback (`--check` checks only) |
| `acorn doctor` | Verify dependencies, sandbox support, and environment health |
| `acorn meetings` | Manage the self-hosted Attendee call-bot stack (`setup`, `status`, `remove`) |
| `acorn secret` | Used inside a bot's shell (`list`, `run --env VAR=NAME -- <cmd>`) |
| `acorn mcp-bridge` | Stdio-to-HTTP MCP bridge for agents |

## Package Map

| Package | Responsibility |
|---|---|
| `cmd/acorn` | CLI entry point, setup, updater, backup/restore, doctor |
| `cmd/acorn-sign` | Signs a release (`tools/release.sh` runs it) |
| `internal/api` | REST endpoints and WebSocket event stream |
| `internal/engine` | Turn orchestration, queues, steering, background tasks, handoffs |
| `internal/acp` & `internal/agents` | ACP agent runtime, registry installation, sign-in flows |
| `internal/native` | Direct API brain loop (Anthropic, OpenAI, OpenRouter, Google, custom) |
| `internal/acorntools` & `internal/mcpx` | Built-in MCP tools exposed to every brain and external MCP connections |
| `internal/approvals` & `internal/outside` | Presets, rules, and second-model safety check |
| `internal/sandbox` | Isolation per bot: `bubblewrap` on Linux, Seatbelt on macOS |
| `internal/vault` & `internal/secretrun` | Encrypted secret storage, `{{secret:NAME}}` substitution, output scrubbing |
| `internal/memory` | Memory of the bots: a folder of files, its commands and its place in the prompt |
| `internal/routines` & `internal/appevents` | Cron/interval schedules and event triggers (email, GitHub, Linear, webhooks) |
| `internal/meetings` | Attendee integration, local recording ingest, transcription, notes |
| `internal/voice` | LiveKit + ElevenLabs realtime voice worker |
| `internal/pages` | Interactive Markdown/HTML pages and structured collections |
| `internal/store` | SQLite persistence and schema migrations |
| `internal/computer` | WebSocket bridge to paired Macs for computer use |

## Evaluation Harnesses

- [`eval/`](eval/README.md) — End-to-end agent performance, simulated 30 days ([`eval/month/`](eval/month/README.md)), and 6-month memory recall ([`eval/life/`](eval/life/README.md)) benchmarks.
- [`voicelab/`](voicelab/README.md) — Automated latency, interruption, and approval-safety tests for voice mode.
- `e2e/` — Tests against a running server with real brains. They and the evals share the client in `eval/acornclient/`.
