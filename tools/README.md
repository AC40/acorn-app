# Tools

Scripts for hosting, releasing, and testing Acorn locally.

| Script | Purpose |
|---|---|
| `hosting.sh` | Provision and manage single-tenant Acorn servers on Hetzner Cloud (`new`, `list`, `update`, `backup`, `link`, `remove`). See [`docs/HOSTING.md`](../docs/HOSTING.md). |
| `release.sh` | Build and package server binaries, Apple apps, `SHA256SUMS`, and GitHub releases (`server`, `apps`, `sums`, `publish`). |
| `testserver.sh` | Spin up isolated scratch Acorn servers on custom ports without touching `~/.acorn`. |
| `breakui.sh` | Seed and run seven synthetic datasets (`demo`, `empty`, `one`, `office`, `huge`, `worst`, `fresh`) with a switcher proxy for UI testing. |
| `readme-shots.sh` | Capture clean, synthetic-data macOS screenshots for `assets/screenshots/` using `breakui.sh` (`demo`) and `apple/Tools/macshots.sh`. |
| `third-party.sh` | Regenerate `THIRD-PARTY.txt` from `server/go.mod` and `third-party-apps.txt`. |
