import AcornKit
@_spi(Tools) import AcornUI
import AppKit
import OffscreenWindow
import SwiftUI

/// The windows, how they look, and the pictures of them.
@MainActor extension Command {
    private static var notificationAccess = NotificationAccess(previewStatus: .allowed)

    private enum Access: String, CaseIterable {
        case denied, notAsked, allowed
        var status: NotificationAccess.Status {
            switch self {
            case .denied: .denied
            case .notAsked: .notAsked
            case .allowed: .allowed
            }
        }
    }

    private static func showSettings(_ section: SettingsSection?, height: Double = 600) {
        Shots.settings?.close()
        // The window opens on the page the app showed last.
        if let section { UserDefaults.standard.set(section.rawValue, forKey: "settings.section") }
        Shots.settings = Shots.makeWindow(MacSettingsView().environment(Shots.app).environment(notificationAccess), size: CGSize(width: 940, height: height))
    }

    static var windows: [Command] {
        [
            Command("size", "size of the main window in points: [1000,700]") { f in
                let s = try f.numbers(2)
                return {
                    Shots.main.setContentSize(CGSize(width: s[0], height: s[1]))
                    Shots.main.setFrameOrigin(OffscreenWindow.origin)
                }
            },
            toggle("borderless", "no title bar: AppKit keeps taps from the views of a titled\nwindow that is not on screen (buttons work in both)") { on in
                let w = Shots.main!, size = w.frame.size
                if on { w.toolbar = nil }
                w.styleMask = on ? [.borderless, .resizable] : OffscreenWindow.style
                w.setFrame(NSRect(origin: OffscreenWindow.origin, size: size), display: true)
            },
            toggle("active", "the window acts as the key window for its own views\n(taps and focus work; the system's focus stays)") { on in
                (Shots.main as! ShotWindow).active = on
                ShotApp.pretends = on
                NotificationCenter.default.post(name: on ? NSWindow.didBecomeKeyNotification : NSWindow.didResignKeyNotification, object: Shots.main)
            },
            toggle("front", "false: as if the user had gone to another app (true at the start:\nwhat is on screen counts as seen)") { AppPresence.shared.force($0) },
            Command("settings", options: ["height"], "open the Settings window on that page: \"appearance\"") { f in
                let section: SettingsSection = try f.one(), height = try f.number("height") ?? 600
                return { showSettings(section, height: height) }
            },
            Command("setting", "the first hit of the search in Settings, opened as ⌘K does: \"dark\"") { f in
                let words = try f.text()
                return {
                    Shots.app.openSettingsWindow = { showSettings(nil) }
                    if !Shots.app.openSetting(matching: words) { throw Problem("no setting \(words)") }
                }
            },
            Command("notificationAccess", "what Settings › Notifications shows as the system's answer, from the next Settings window on") { f in
                let access: Access = try f.one()
                return { notificationAccess = NotificationAccess(previewStatus: access.status) }
            },
            Command("quick", options: ["bot", "send"], "the quick message with this text (window \"quick\"), to that bot; \"send\":true sends it") { f in
                let text = try f.text(), name = try f.text("bot"), sends = try f.flag("send") ?? false
                return {
                    QuickMessageCenter.shared.fill(text, bot: try name.map { try bot($0).id }, send: sends ? Shots.store : nil)
                    if Shots.quick == nil { Shots.quick = Shots.makeWindow(QuickMessageCenter.shared.content(Shots.app), size: CGSize(width: 680, height: 620)) }
                }
            },
            Command("theme", "the theme of the app") { f in
                let theme: AcornTheme = try f.one()
                return { UserDefaults.standard.set(theme.rawValue, forKey: AcornTheme.key) }
            },
            Command("scheme", "the appearance of the app") { f in
                let mode: AppearanceMode = try f.one()
                return { UserDefaults.standard.set(mode.rawValue, forKey: "appearance") }
            },
            toggle("contrast", "Increase Contrast, for Acorn's own colors") { on in
                AcornContrast.forced = on ? true : nil
                // Colors are asked for again only when something is built again.
                let theme = UserDefaults.standard.string(forKey: AcornTheme.key) ?? "acorn"
                UserDefaults.standard.set(theme == "quiet" ? "acorn" : "quiet", forKey: AcornTheme.key)
                try await Task.sleep(for: .milliseconds(200))
                UserDefaults.standard.set(theme, forKey: AcornTheme.key)
            },
            plain("looks", "print the appearance of the app, the window and its popover") {
                let w = Shots.main!
                print("looks app", NSApp.effectiveAppearance.name.rawValue, "window", w.appearance?.name.rawValue ?? "-", w.effectiveAppearance.name.rawValue,
                      "popover", w.childWindows?.last?.effectiveAppearance.name.rawValue ?? "-")
            },
            Command("wait", "milliseconds") { f in
                let ms = try f.whole()
                return { try await Task.sleep(for: .milliseconds(ms)) }
            },
            Command("shot", options: ["window"], "a picture of the window: outdir/<name>.png") { f in
                let name = try f.text(), which = try f.window()
                return {
                    try await Task.sleep(for: .milliseconds(400))
                    try Shots.shot(Shots.window(which), name)
                }
            },
            Command("frames", options: ["count", "every"], "pictures of the main window every few ms, for an animation (after a click):\noutdir/<name>-00.png …") { f in
                let name = try f.text(), count = try f.whole("count") ?? 30, every = try f.whole("every") ?? 12
                return { try await Shots.frames(name, count: count, every: every) }
            },
        ]
    }
}
