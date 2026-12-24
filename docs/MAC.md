# The Mac app

Acorn needs macOS 26 and works on Macs with Apple silicon and with Intel.

## Install it

The quick way is one line in the program Terminal:

```bash
curl -fsSL https://github.com/AC40/acorn-app/releases/latest/download/install-mac-app.sh | bash
```

It downloads Acorn, compares its checksum, puts it into Applications and opens it.

Without Terminal:

1. Download [Acorn-mac.dmg](https://github.com/AC40/acorn-app/releases/latest/download/Acorn-mac.dmg), open it, and drag Acorn onto Applications.
2. Open Acorn. macOS says that Apple could not check it. Press **Done**, not "Move to Trash".
3. Open **System Settings › Privacy & Security** and scroll to the end. Press **Open Anyway** next to Acorn, and confirm with your password or Touch ID.

You do this once. macOS asks because Acorn is not registered with Apple, which costs money each year. If you want to check your download yourself, compare it with `SHA256SUMS` on the release page: `shasum -a 256 ~/Downloads/Acorn-mac.dmg`.

## Connect it

- You got a link: open it, or paste it as the address in Acorn.
- You run the server yourself: run `acorn pair` there and type the address and the code. See [Run your own server](SELF-HOSTING.md).

## Update it

Acorn looks for a new version once a day and shows it in **Settings › About**. Press **Update Now**. Acorn installs it only when the same developer signed it. You can turn the daily look off there.

## Put Acorn on your iPhone

Open **Settings › iPhone**. [This guide](IPHONE.md) shows each step.

## Remove it

Quit Acorn and move it from Applications to the Trash. The server and your bots stay as they are. To disconnect the Mac too, remove it in **Settings › Server & Devices** on another device.
