# Deployment & Installers

Files for installing and running the Acorn server and macOS app. For full instructions, see [`docs/SELF-HOSTING.md`](../docs/SELF-HOSTING.md) and [`docs/MAC.md`](../docs/MAC.md).

| File | Purpose |
|---|---|
| `install.sh` | One-command Linux/macOS server installer (user service, root VPS with Let's Encrypt HTTPS, `--uninstall`) |
| `install-mac-app.sh` | Downloads, verifies (signature and `SHA256SUMS`), installs `Acorn.app` to `/Applications`, and launches it |
| `Dockerfile` | Multi-stage container image for the Acorn server (with `bubblewrap`, Node.js, and `uv`) |
| `github/workflows/` | GitHub Actions of the public repository. `tools/public-copy.sh` puts them into `.github/workflows` there |
| `compose.yaml` | Docker Compose file for the ready image `ghcr.io/ac40/acorn-app`, configured for `bubblewrap` sandboxing inside the container |
| `docker-start.sh` | Container entrypoint script |
| `cloud-init.yaml` | Cloud-init *User Data* template for zero-SSH VPS provisioning |
