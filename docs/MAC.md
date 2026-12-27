# Mac App

Acorn for Mac requires **macOS 26** and runs natively on both Apple silicon and Intel Macs.

## Install

### Option 1: One-line installer (recommended)

```bash
curl -fsSL https://github.com/AC40/acorn-app/releases/latest/download/install-mac-app.sh | bash
```

This downloads the latest release, checks its signature, installs `Acorn.app` into `/Applications`, and opens it.

### Option 2: Download the DMG manually

1. Download [Acorn-mac.dmg](https://github.com/AC40/acorn-app/releases/latest/download/Acorn-mac.dmg), open it, and drag **Acorn** into **Applications**.
2. Launch Acorn. Because builds aren't notarized with Apple yet, macOS will warn that it couldn't verify the app—click **Done** (not *Move to Trash*).
3. Open **System Settings › Privacy & Security**, scroll to the bottom, click **Open Anyway** next to Acorn, and confirm with Touch ID or your password.

You only need to approve it once. To verify the download manually against `SHA256SUMS` from the release page:

```bash
shasum -a 256 ~/Downloads/Acorn-mac.dmg
```

## Connect to Your Server

- **Have a pairing link?** Open it in Safari or paste it directly into Acorn's address field.
- **No server yet?** **Look Around First** opens Acorn with made-up bots. Nothing leaves your Mac, and nothing is kept.
- **Running your own server?** Run `acorn pair` on the server and enter the address and 6-digit code. See [Self-Hosting](SELF-HOSTING.md).

## Updates

Acorn checks GitHub Releases every hour. When there is a new version, a button at the bottom of the sidebar says so. It updates your server first, then this app; the iPhone app follows from the Mac. The × hides it until the next version. You also find the update in **Settings › About**. Updates are only applied if the release is signed with Acorn's key and the app by the same developer identity. You can turn off these checks on the same screen.

To get new things before the next release, turn on **Settings › Server › Nightly versions**. It counts for your server and all its apps. Nightly versions are less tested, so expect faults.

## Install on iPhone

Open **Settings › Devices › Acorn for iPhone** inside the Mac app to sign and install Acorn onto your iPhone with a free Apple account. See the [iPhone guide](IPHONE.md) for details.

## Uninstall

Quit Acorn and drag `Acorn.app` from `/Applications` to the Trash. Your server and bots keep running unaffected. To revoke this Mac's access token, remove it under **Settings › Devices** from another paired device.
