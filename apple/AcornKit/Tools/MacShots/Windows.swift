import AcornKit
@_spi(Tools) import AcornUI
import AppKit
import OffscreenWindow
import SwiftUI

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
        if let section { UserDefaults.standard.set(section.rawValue, forKey: "settings.section") }
        Shots.settings = Shots.makeWindow(MacSettingsView().environment(Shots.app).environment(notificationAccess), size: CGSize(width: 940, height: height))
    }

    private static func frame(_ text: String) throws -> CGRect {
        let n = text.split(separator: ",").compactMap { Double($0) }
        guard n.count == 4 else { throw Problem("\(text) is not x,y,width,height") }
        return CGRect(x: n[0], y: n[1], width: n[2], height: n[3])
    }

    private enum SlideHow: String, CaseIterable { case button, key }

    private static func slide(_ how: SlideHow) async throws {
        guard let split = Shots.views(NSSplitView.self, in: Shots.main).first(where: { $0.arrangedSubviews.count > 1 }),
              split.delegate is NSSplitViewController else { throw Problem("no split view") }
        let start = Date(), window = Shots.main.frame.width
        var last = "", worst: CGFloat = 0
        switch how {
        case .key: Shots.app.perform(.sidebar)
        case .button: try Pointer.pressSidebarButton(in: Shots.main)
        }
        while Date().timeIntervalSince(start) < 0.7 {
            let columns = split.arrangedSubviews.map { $0.convert($0.bounds, to: nil) }
            worst = max(worst, columns.map { max(-$0.minX, $0.maxX - window) }.max() ?? 0, Shots.main.frame.width - window)
            let line = columns.map { "\(Int($0.minX))+\(Int($0.width))" }.joined(separator: " | ")
            if line != last { print("slide", Int(Date().timeIntervalSince(start) * 1000), "ms", line) }
            last = line
            try await Task.sleep(for: .milliseconds(4))
        }
        print("slide window", Int(window), "to", Int(Shots.main.frame.width), "floating sidebar", Shots.app.floatsSidebar)
        if worst > 1 { throw Problem("the split view was \(Int(worst)) points out of the window") }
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
            Command("quick", options: ["bot", "files", "send"], "the quick message with this text (window \"quick\"), to that bot, with these files\n(next to the script); \"send\":true sends it") { f in
                let text = try f.text(), name = try f.text("bot"), files = try f.texts("files") ?? [], sends = try f.flag("send") ?? false
                return {
                    let id = try name.map { try bot($0).id }, urls = files.map { Shots.folder.appendingPathComponent($0) }
                    await QuickMessageCenter.shared.fill(text, bot: id, files: urls, in: Shots.store, sends: sends)
                    if Shots.quick == nil { Shots.quick = Shots.makeWindow(QuickMessageCenter.shared.content(Shots.app), size: CGSize(width: 680, height: 620)) }
                }
            },
            Command("choose", options: ["windows", "controls"], "the frozen screen (window \"choice\") with the picture of \"screenPicture\", in this size: [1512,982].\n\"windows\", \"controls\": made-up frames as \"x,y,width,height\", the front one first.\nThe chosen area goes into the window \"quick\"") { f in
                let size = try f.numbers(2), frames = try ["windows", "controls"].map { try (f.texts($0) ?? []).map(frame) }
                return {
                    guard let image = ScreenGrab.previewPicture else { throw Problem("\"screenPicture\" comes first") }
                    ScreenChoiceStage.store = Shots.store
                    let stage = ScreenChoiceStage(image, size: CGSize(width: size[0], height: size[1]), windows: frames[0], controls: frames[1],
                                                  chosen: { print("chosen", Int($0.minX), Int($0.minY), Int($0.width), Int($0.height)) }, cancelled: { print("choice cancelled") })
                    let w = Shots.makeWindow(stage.ignoresSafeArea(), size: CGSize(width: size[0], height: size[1]))
                    w.styleMask = .borderless
                    w.setFrame(NSRect(origin: OffscreenWindow.origin, size: CGSize(width: size[0], height: size[1])), display: true)
                    Shots.choice = w
                    Shots.quick = Shots.makeWindow(QuickMessageCenter.shared.askContent(Shots.app), size: CGSize(width: 680, height: 620))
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
                let theme = UserDefaults.standard.string(forKey: AcornTheme.key) ?? "acorn"
                UserDefaults.standard.set(theme == "quiet" ? "acorn" : "quiet", forKey: AcornTheme.key)
                try await Task.sleep(for: .milliseconds(200))
                UserDefaults.standard.set(theme, forKey: AcornTheme.key)
            },
            Command("slide", "switch the sidebar (\"button\": as the title bar's button, \"key\": as the shortcut)\nand print where the columns are; fails when they leave the window") { f in
                let how: SlideHow = try f.one()
                return { try await slide(how) }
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
            Command("film", options: ["ms"], "pictures of the main window from now on, while the next lines run, each one that differs from the one before:\noutdir/<name>/<ms since the start>_<bands>.png holds the bands of 20 points that changed, and the places of the texts in layout.csv") { f in
                let name = try f.text(), ms = try f.whole("ms") ?? 2000
                return { try Film.start(name, ms: ms) }
            },
            plain("filmEnd", "wait for the end of the film") { try await Film.end() },
        ]
    }
}
