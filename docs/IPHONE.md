# iPhone App

Acorn requires **iOS 26**. Because Acorn isn't on the App Store, iOS requires the app to be signed with your own Apple account—a free Apple account is all you need, and the Mac app handles the signing and renewal for you.

## Install Using the Mac App (Recommended)

Open **Settings › iPhone** in Acorn on your Mac. The checklist detects what's already ready and walks you through each step:

1. **Install Xcode** from the Mac App Store (free; it's a large download). Open it once, accept the license, and install the **iOS** platform component when prompted.
2. **Sign in to Xcode:** Open **Xcode › Settings › Accounts**, click **+**, and sign in with your Apple account. Acorn never sees your Apple credentials.
3. **Connect your iPhone** via USB, unlock it, and tap **Trust**. After initial setup, renewals and updates work wirelessly over Wi-Fi.
4. **Enable Developer Mode** on your iPhone: **Settings › Privacy & Security › Developer Mode** (at the bottom). Your iPhone will restart once. *(If the toggle doesn't appear, plug the iPhone into your Mac while Xcode is open.)*
5. Click **Install Acorn on iPhone** in the Mac app (takes about a minute). If macOS asks whether `codesign` may access your keychain, choose **Always Allow**.
6. On your iPhone, go to **Settings › General › VPN & Device Management**, tap your Apple account, and tap **Trust**.
7. Click **Open on iPhone** on your Mac. Acorn launches already paired with your server.

### Automatic 7-day renewal

Apps signed with a free Apple account expire after 7 days (Acorn won't open until re-signed, though no data is lost). Whenever your Mac is running Acorn and your iPhone is on the same Wi-Fi network, Acorn automatically re-signs itself before expiration and pushes app updates. You can see the next expiry date in **Settings › iPhone**.

- A **free Apple account** supports up to 3 sideloaded apps per iPhone and renews every 7 days.
- A **paid Apple Developer account** signs for a full year.

---

## Install Without Xcode

You can sideload [Acorn-iOS.ipa](https://github.com/AC40/acorn-app/releases/latest/download/Acorn-iOS.ipa) using third-party tools:

- **[AltStore](https://altstore.io)** — Runs on Mac or Windows and refreshes signatures automatically over Wi-Fi.
- **[Sideloadly](https://sideloadly.io)** — Installs `.ipa` files over USB.

These tools are third-party and require your Apple account directly (many people use a secondary Apple account). Note that the Share Sheet extension and Home Screen widgets may not be available with this method.

Once installed, open Acorn and scan the QR code from `acorn pair` (or **Settings › Server & Devices › Pair another device** on your Mac), or open your pairing link on the iPhone.

---

## Troubleshooting

| Symptom | Fix |
|---|---|
| *"Unable to verify"* or app closes immediately | Complete Step 6 (*Trust* your developer profile in iPhone Settings) while online. |
| App stopped opening after a week | The 7-day signature expired. Click **Install Again** in **Settings › iPhone** on your Mac. |
| *"Has three apps from free Apple accounts already"* | Remove one of your other sideloaded apps on the iPhone. |
| *"Made too many App IDs this week"* | Free Apple accounts allow 10 new App IDs per 7 days, and Acorn uses 3 (app + share extension + widgets). Wait a few days and retry. |
| *"Xcode does not have its iOS part yet"* | Open **Xcode › Settings › Components** and download the iOS platform. |
| iPhone doesn't appear in the list | Unlock the phone, plug it in via USB, and tap **Trust**. |

Detailed Xcode/signing logs are saved on your Mac at `~/Library/Logs/Acorn/iphone-install.log`.
