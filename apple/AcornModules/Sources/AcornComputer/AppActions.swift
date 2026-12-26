#if os(macOS)
import AppKit
import ApplicationServices
import Foundation

enum AppActions {
    struct RunningApp: Sendable {
        var name: String
        var bundleId: String?
        var pid: Int32
        var active: Bool
        var hidden: Bool
    }

    @MainActor
    static func runningApps() -> [RunningApp] {
        NSWorkspace.shared.runningApplications
            .filter { $0.activationPolicy == .regular }
            .map { RunningApp(name: $0.localizedName ?? $0.bundleIdentifier ?? "Unknown", bundleId: $0.bundleIdentifier,
                              pid: $0.processIdentifier, active: $0.isActive, hidden: $0.isHidden) }
    }

    @MainActor
    static func frontmost() -> (name: String?, bundleId: String?, pid: Int32?) {
        let app = NSWorkspace.shared.frontmostApplication
        return (app?.localizedName, app?.bundleIdentifier, app?.processIdentifier)
    }

    /// Whether keys that are sent to no app in particular reach Acorn. The panel for a
    /// quick message has the keyboard while another app is in front.
    @MainActor
    static var hasOwnKeyboard: Bool { frontmost().pid == getpid() || NSApplication.shared.keyWindow != nil }

    /// Whether a click there would land in a window of Acorn. The glow around the
    /// screens lets clicks through and does not count.
    @MainActor
    static func isOwnWindow(at point: CGPoint) -> Bool {
        // AppKit counts from the bottom of the main display.
        let flipped = NSPoint(x: point.x, y: CGDisplayBounds(CGMainDisplayID()).height - point.y)
        let number = NSWindow.windowNumber(at: flipped, belowWindowWithWindowNumber: 0)
        return NSApplication.shared.window(withWindowNumber: number) != nil
    }

    /// Title of the focused window of an app: Accessibility first, then the window list
    /// (which only has titles with Screen Recording). nil if neither is allowed.
    static func windowTitle(pid: Int32) -> String? {
        if ComputerPermissions.accessibility,
           let window = AXApp.elementAttr(AXUIElementCreateApplication(pid), kAXFocusedWindowAttribute),
           let title = AXApp.string(window, kAXTitleAttribute), !title.isEmpty { return title }
        guard let list = CGWindowListCopyWindowInfo([.optionOnScreenOnly, .excludeDesktopElements], kCGNullWindowID) as? [[String: Any]] else {
            return nil
        }
        for w in list {
            guard (w[kCGWindowOwnerPID as String] as? Int32) == pid,
                  (w[kCGWindowLayer as String] as? Int) == 0 else { continue }
            if let name = w[kCGWindowName as String] as? String, !name.isEmpty { return name }
        }
        return nil
    }

    enum OpenTarget: Equatable, Sendable {
        case url(URL)
        case file(URL)
        case application(URL)
    }

    static let applicationFolders: [String] = [
        "/Applications", "/Applications/Utilities", "/System/Applications", "/System/Applications/Utilities",
        NSHomeDirectory() + "/Applications", "/System/Library/CoreServices", "/System/Volumes/Preboot/Cryptexes/App/System/Applications",
    ]

    /// Works out what `open {target}` means: a URL, a file or folder, or an app (by name or bundle id).
    static func resolve(_ raw: String) throws -> OpenTarget {
        let target = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        if let url = URL(string: target), let scheme = url.scheme, target.contains(":"),
           !target.hasPrefix("/"), scheme.count > 1, scheme.allSatisfy({ $0.isLetter || $0 == "+" || $0 == "-" || $0 == "." }) {
            if url.isFileURL {
                guard FileManager.default.fileExists(atPath: url.path) else { throw notFound(url.path) }
                return url.pathExtension == "app" ? .application(url) : .file(url)
            }
            return .url(url)
        }
        if target.hasPrefix("/") || target.hasPrefix("~") || target.hasPrefix("./") {
            let path = (target as NSString).expandingTildeInPath
            guard FileManager.default.fileExists(atPath: path) else { throw notFound(path) }
            let url = URL(fileURLWithPath: path)
            return url.pathExtension == "app" ? .application(url) : .file(url)
        }
        if let app = findApplication(target) { return .application(app) }
        // A bare domain like "example.com" or "www.apple.com/de".
        if !target.contains(" "), let dot = target.firstIndex(of: "."), dot != target.startIndex,
           let tld = target[target.index(after: dot)...].split(separator: "/").first?.split(separator: ".").last,
           tld.count >= 2, tld.allSatisfy(\.isLetter), !target.hasSuffix(".app"), let url = URL(string: "https://\(target)") {
            return .url(url)
        }
        throw ComputerError(.notFound, "No app, file or website called \"\(target)\" was found on this Mac.",
                            hint: "Give the full app name (for example \"Visual Studio Code\"), a bundle id, a full URL or an absolute path.")
    }

    private static func notFound(_ path: String) -> ComputerError {
        ComputerError(.notFound, "Nothing exists at \(path).")
    }

    /// Finds an installed app by name ("Safari", "safari.app") or bundle id ("com.apple.Safari").
    static func findApplication(_ name: String) -> URL? {
        let fm = FileManager.default
        if name.contains("."), !name.contains(" "), !name.lowercased().hasSuffix(".app"),
           let url = NSWorkspace.shared.urlForApplication(withBundleIdentifier: name) {
            return url
        }
        var wanted = name.lowercased()
        if !wanted.hasSuffix(".app") { wanted += ".app" }
        for folder in applicationFolders {
            guard let items = try? fm.contentsOfDirectory(atPath: folder) else { continue }
            if let hit = items.first(where: { $0.lowercased() == wanted }) {
                return URL(fileURLWithPath: folder).appendingPathComponent(hit)
            }
        }
        // A running app with that (localized) name.
        if let running = NSWorkspace.shared.runningApplications.first(where: {
            $0.localizedName?.lowercased() == name.lowercased()
        }), let url = running.bundleURL {
            return url
        }
        return nil
    }

    /// Opens the target. `background` keeps the user's front app in front (like `open -g`).
    @MainActor
    static func open(_ target: OpenTarget, background: Bool) async throws -> String {
        let config = NSWorkspace.OpenConfiguration()
        config.activates = !background
        switch target {
        case .url(let url), .file(let url):
            let shown = url.isFileURL ? url.path : url.absoluteString
            if !background {
                guard NSWorkspace.shared.open(url) else { throw ComputerError(.failed, "macOS could not open \(shown).") }
                return shown
            }
            do {
                _ = try await NSWorkspace.shared.open(url, configuration: config)
                return shown
            } catch {
                throw ComputerError(.failed, "macOS could not open \(shown): \(error.localizedDescription)")
            }
        case .application(let url):
            do {
                let app = try await NSWorkspace.shared.openApplication(at: url, configuration: config)
                return app.localizedName ?? url.deletingPathExtension().lastPathComponent
            } catch {
                throw ComputerError(.failed, "Could not open \(url.lastPathComponent): \(error.localizedDescription)")
            }
        }
    }
}
#endif
