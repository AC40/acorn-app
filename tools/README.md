# Tools

Scripts for hosting, releasing, and testing Acorn locally.

| Script | Purpose |
|---|---|
| `hosting.sh` | Provision and manage single-tenant Acorn servers on Hetzner Cloud (`new`, `list`, `update`, `backup`, `link`, `remove`). See [`docs/HOSTING.md`](../docs/HOSTING.md). |
| `install_test.sh` | Test `deploy/install.sh` in a home folder of its own, with stand-ins for `systemctl` and the internet (Linux, not as root). |
| `release.sh` | Build and package server binaries (also as `.gz`, which the installer and the updater prefer), Apple apps, signed `SHA256SUMS`, and GitHub releases (`server`, `apps`, `sums`, `publish`). `key` prints the public key. |
| `ship.sh` | Everything a new public version needs, in one command: `ship.sh nightly` or `ship.sh release`. It builds in a checkout of its own, so commits to main do not disturb it. It checks first, then it runs all Swift tests of that commit on the Mac (`apple/Tools/test.sh --complete`), builds and signs, and then it asks nothing and publishes. A Swift test that fails or is skipped stops it before anything is built or public, and there is no option to leave the tests out. It is not in the public copy. |
| `scripts_test.sh` | Test the limits of `hosting.sh` and `public-copy.sh`, the report of skipped Swift tests in `check.sh`, and that `ship.sh` publishes nothing after a failed or skipped Swift test. It uses stand-ins for `hcloud`, `ssh`, `gh` and `swift`; the part for `ship.sh` needs zsh. |
| `deploy-live_test.sh` | Test `deploy-live.sh`, the update of the server of the owner, with real servers on free ports. It is not in the public copy and not in `check.sh`: run it by hand after a change of that script. |
| `testserver.sh` | Spin up isolated scratch Acorn servers on custom ports without touching `~/.acorn`. |
| `breakui.sh` | Seed and run seven synthetic datasets (`demo`, `empty`, `one`, `office`, `huge`, `worst`, `fresh`) with a switcher proxy for UI testing. |
| `readme-shots.sh` | Capture clean, synthetic-data macOS screenshots for `assets/screenshots/` using `breakui.sh` (`demo`) and `apple/Tools/macshots.sh`. |
| `check.sh` | All checks at the same time: Go tests, on Linux the tests of the installer, the scripts and the feedback relay, lint (Go, Python, shell, workflows, the translations of the apps), a search for secrets, and on a Mac the Swift tests, with the number, names and reasons of the skipped ones. `tools/check.sh lint secrets` runs only these. |
| `third-party.sh` | Regenerate `THIRD-PARTY.txt` from `server/go.mod` and `third-party-apps.txt`. |

## Checks on GitHub

The workflows are in [`deploy/github/workflows/`](../deploy/github/workflows): `checks.yml` runs `check.sh` on Linux and macOS for every change, and `docker.yml` builds the Docker image of a release. GitHub runs only what is in `.github/workflows`. `tools/public-copy.sh` puts them there in the public copy, so they run in the public repository. They are not in that place here, because the token that pushes this repository may not change workflows.

To turn them on in another repository (a fork, or the private one):

1. Push with a token that may change workflows (`gh auth refresh -s workflow`).
2. Copy them: `mkdir -p .github && cp -r deploy/github/workflows .github/`.
3. Change `AC40/acorn-app` in the `if:` lines to the name of that repository.

The actions are fixed by commit. For a new version, change the commit and the comment after it, then run `tools/check.sh lint`.
