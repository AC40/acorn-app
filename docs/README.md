# Acorn Documentation

## Getting Started

- **[Self-Hosting](SELF-HOSTING.md)** — Install the server at home (with Tailscale), on a VPS with automatic HTTPS, or with Docker.
- **[Mac App](MAC.md)** — Install, open unsigned builds, pair with your server, and keep updated.
- **[iPhone App](IPHONE.md)** — Install onto your iPhone with a free Apple account (with automatic Wi-Fi renewal) or via AltStore / Sideloadly.

## Features & Security

- **[Calls & Meetings](CALLS.md)** — Send a self-hosted bot into calls, record directly on Mac or iPhone, and generate transcripts and notes.
- **[Security & Sandboxing](SAFETY.md)** — How Linux `bubblewrap` isolation, the secret vault, approvals, and Mac computer use work.
- **[Privacy](PRIVACY.md)** — What the apps send to the makers of Acorn, field by field, and when.

## Hosting & Operations

- **[Hosting for Others](HOSTING.md)** — Running isolated Acorn servers for friends or customers (Hetzner script, sizing, and compliance notes).

## Development

- **[Contributing](../CONTRIBUTING.md)** — Local setup, tests, and repo conventions.
- **[Client Protocol](PROTOCOL.md)** — Complete HTTP and WebSocket API specification between `server/` and `apple/`.
- **[Languages](TRANSLATING.md)** — How to add a text to the apps, and how to add a language.
- **[UI Design System](DESIGN.md)** — Shared SwiftUI components, naming rules, and guidelines for the Apple apps.
- **[Server Overview](../server/README.md)** — Go packages, CLI subcommands, and evaluation harnesses.
- **[Apple Apps Overview](../apple/README.md)** — XcodeGen project layout, `AcornKit`, and `AcornModules`.
