# Acorn on your iPhone

Acorn is not in the App Store. An iPhone starts such an app only when it is signed with the Apple account of its owner. The Acorn app on your Mac does this for you. A free Apple account is enough. Your iPhone needs iOS 26.

## With the Mac app

Open **Settings › iPhone** in Acorn on the Mac. The page shows what is there and what is missing, and follows along while you do the steps.

1. **Xcode.** This is Apple's free program that signs apps. Get it from the App Store. It is large (several GB), so this takes the longest. Open it once, accept the license, and choose iOS when it asks what to install.
2. **Apple account.** In Xcode open **Settings › Accounts**, press **+** and sign in. You sign in at Apple. Acorn never sees your password.
3. **iPhone.** Connect it with a cable, unlock it and tap **Trust**. Later it also works without the cable, in the same Wi-Fi.
4. **Developer Mode.** On the iPhone: **Settings › Privacy & Security › Developer Mode**, at the end of the page. The iPhone restarts once. If the switch is not there yet, connect the iPhone to the Mac with Xcode open.
5. Press **Install Acorn on iPhone** in Acorn. It takes about a minute. If macOS asks whether "codesign" may use a key, press **Always Allow**.
6. On the iPhone open **Settings › General › VPN & Device Management**, tap your Apple account, and tap **Trust**.
7. Press **Open on iPhone** in Acorn on the Mac. Acorn starts on the iPhone and is connected to your server.

### It ends after some days, and starts again by itself

Apple ends the signature of a free account after some days (usually 7). Acorn then does not start on the iPhone until it is signed again. Nothing is lost.

Your Mac takes care of it: while Acorn runs there and the iPhone is in the same network, it signs the app again before the end, and installs new versions too. You see the date in **Settings › iPhone**. With a paid Apple developer account the signature lasts a year.

Apple allows three such apps on one iPhone with a free account.

## Without Xcode

Free programs can do the same with the file [Acorn-iOS.ipa](https://github.com/AC40/acorn-app/releases/latest/download/Acorn-iOS.ipa):

- [AltStore](https://altstore.io) runs on a Mac or a Windows PC and renews the signature by itself.
- [Sideloadly](https://sideloadly.io) installs a file over a cable.

They are not made by us, and they ask for your Apple account themselves. Many people use a second Apple account for that. The share sheet and the widgets may be missing with this way.

Then connect the app: scan the QR code of `acorn pair` or of **Settings › Server & Devices › Pair another device** on your Mac, or open your link on the iPhone.

## When something does not work

| What you see | What helps |
|---|---|
| "Unable to verify", or Acorn closes at once | Do step 6. The iPhone needs the internet for it. |
| Acorn was there and does not open any more | The signature ended. Press **Install Again** on the Mac. |
| "has three apps from free Apple accounts already" | Delete one of the others. |
| "made too many app ids this week" | A free account may make 10 in 7 days, and Acorn needs 3. Wait some days. |
| "Xcode does not have its iOS part yet" | In Xcode: **Settings › Components**, get iOS. |
| The iPhone is not in the list | Unlock it, connect it with a cable, and tap Trust. |

What Apple's tools said is in `~/Library/Logs/Acorn/iphone-install.log` on the Mac.
