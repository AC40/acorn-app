#if os(macOS)
import AppKit
import Carbon.HIToolbox
import CoreGraphics
import Foundation
@preconcurrency import ScreenCaptureKit
import UniformTypeIdentifiers

// MARK: - Screenshots

enum ScreenCapture {
    /// Geometry of the main display (the one with the menu bar).
    static func mainDisplayGeometry() -> ScreenGeometry {
        let id = CGMainDisplayID()
        let bounds = CGDisplayBounds(id)
        var scale = 1.0
        if let mode = CGDisplayCopyDisplayMode(id), bounds.width > 0 {
            scale = Double(mode.pixelWidth) / bounds.width
        }
        return ScreenGeometry(displayBounds: bounds, backingScale: scale)
    }

    /// Captures the main display at the screenshot size, without the given windows (our overlays).
    static func captureMainDisplay(geometry: ScreenGeometry, excludingWindowIDs: Set<CGWindowID>) async throws -> CGImage {
        guard ComputerPermissions.screenRecording else { throw ComputerPermissions.screenRecordingError() }
        let content: SCShareableContent
        do {
            content = try await SCShareableContent.excludingDesktopWindows(false, onScreenWindowsOnly: true)
        } catch {
            throw ComputerError(.screenRecordingDenied, "macOS refused the screenshot: \(error.localizedDescription)",
                                hint: ComputerPermissions.screenRecordingError().hint)
        }
        let mainID = CGMainDisplayID()
        guard let display = content.displays.first(where: { $0.displayID == mainID }) ?? content.displays.first else {
            throw ComputerError(.failed, "No display was found to capture.")
        }
        let excluded = content.windows.filter { excludingWindowIDs.contains($0.windowID) }
        let filter = SCContentFilter(display: display, excludingWindows: excluded)
        let config = SCStreamConfiguration()
        let size = geometry.imageSize
        config.width = size.width
        config.height = size.height
        config.showsCursor = true
        config.scalesToFit = true
        config.captureResolution = .best
        do {
            return try await SCScreenshotManager.captureImage(contentFilter: filter, configuration: config)
        } catch {
            throw ComputerError(.failed, "The screenshot failed: \(error.localizedDescription)")
        }
    }

    static func pngData(_ image: CGImage) throws -> Data {
        let data = NSMutableData()
        guard let dest = CGImageDestinationCreateWithData(data, UTType.png.identifier as CFString, 1, nil) else {
            throw ComputerError(.failed, "Could not encode the screenshot.")
        }
        CGImageDestinationAddImage(dest, image, nil)
        guard CGImageDestinationFinalize(dest) else { throw ComputerError(.failed, "Could not encode the screenshot.") }
        return data as Data
    }
}

// MARK: - Mouse and keyboard

/// Posts real input events. Every function needs the Accessibility permission
/// (macOS drops the events silently without it, so callers check first).
enum InputEvents {
    enum Button: String { case left, right, middle }

    /// Marks events we post, so they can be told apart from the user's.
    static let eventMarker: Int64 = 0x4143_4F52_4E // "ACORN"

    private static func source() -> CGEventSource? {
        let s = CGEventSource(stateID: .hidSystemState)
        s?.localEventsSuppressionInterval = 0
        return s
    }

    /// Posts to the whole system, or (background mode) only to the process `pid`,
    /// which neither moves the pointer nor changes focus.
    private static func post(_ e: CGEvent?, pid: pid_t? = nil) {
        guard let e else { return }
        e.setIntegerValueField(.eventSourceUserData, value: eventMarker)
        if let pid { e.postToPid(pid) } else { e.post(tap: .cghidEventTap) }
    }

    static func move(to p: CGPoint) {
        post(CGEvent(mouseEventSource: source(), mouseType: .mouseMoved, mouseCursorPosition: p, mouseButton: .left))
    }

    static func click(at p: CGPoint, button: Button, count: Int) async {
        let (down, up, cg): (CGEventType, CGEventType, CGMouseButton) = switch button {
        case .left: (.leftMouseDown, .leftMouseUp, .left)
        case .right: (.rightMouseDown, .rightMouseUp, .right)
        case .middle: (.otherMouseDown, .otherMouseUp, .center)
        }
        move(to: p)
        try? await Task.sleep(for: .milliseconds(30))
        let src = source()
        for i in 1...max(1, min(count, 3)) {
            let d = CGEvent(mouseEventSource: src, mouseType: down, mouseCursorPosition: p, mouseButton: cg)
            d?.setIntegerValueField(.mouseEventClickState, value: Int64(i))
            post(d)
            let u = CGEvent(mouseEventSource: src, mouseType: up, mouseCursorPosition: p, mouseButton: cg)
            u?.setIntegerValueField(.mouseEventClickState, value: Int64(i))
            post(u)
            if i < count { try? await Task.sleep(for: .milliseconds(40)) }
        }
    }

    static func drag(from a: CGPoint, to b: CGPoint, steps: Int = 24) async throws {
        let src = source()
        move(to: a)
        try await Task.sleep(for: .milliseconds(40))
        post(CGEvent(mouseEventSource: src, mouseType: .leftMouseDown, mouseCursorPosition: a, mouseButton: .left))
        try? await Task.sleep(for: .milliseconds(60))
        defer {
            // Always release the button, even when cancelled.
            post(CGEvent(mouseEventSource: src, mouseType: .leftMouseUp, mouseCursorPosition: b, mouseButton: .left))
        }
        for i in 1...steps {
            let t = Double(i) / Double(steps)
            let eased = t * t * (3 - 2 * t)
            let p = CGPoint(x: a.x + (b.x - a.x) * eased, y: a.y + (b.y - a.y) * eased)
            post(CGEvent(mouseEventSource: src, mouseType: .leftMouseDragged, mouseCursorPosition: p, mouseButton: .left))
            try await Task.sleep(for: .milliseconds(12))
        }
    }

    /// `dy` > 0 scrolls down (content moves up), `dx` > 0 scrolls right. Pixels.
    static func scroll(at p: CGPoint, dx: Int32, dy: Int32) async {
        move(to: p)
        try? await Task.sleep(for: .milliseconds(30))
        // Send in steps so apps with momentum handling see a natural scroll.
        let steps = max(1, Int(max(abs(dx), abs(dy)) / 120) + 1)
        for _ in 0..<steps {
            let e = CGEvent(scrollWheelEvent2Source: source(), units: .pixel, wheelCount: 2,
                            wheel1: -dy / Int32(steps), wheel2: -dx / Int32(steps), wheel3: 0)
            post(e)
            try? await Task.sleep(for: .milliseconds(16))
        }
    }

    /// Types any text (emoji, accents, any script) as Unicode key events.
    static func type(_ text: String, toPid pid: pid_t? = nil, isCancelled: @Sendable () -> Bool) async throws {
        let src = pid == nil ? source() : CGEventSource(stateID: .privateState)
        var pending: [UniChar] = []
        func flush() {
            guard !pending.isEmpty else { return }
            // Key events carry at most 20 UTF-16 units.
            var i = 0
            while i < pending.count {
                var end = min(i + 20, pending.count)
                // Don't split a surrogate pair.
                if end < pending.count, UTF16.isLeadSurrogate(pending[end - 1]) { end -= 1 }
                let slice = Array(pending[i..<end])
                let down = CGEvent(keyboardEventSource: src, virtualKey: 0, keyDown: true)
                down?.flags = []
                down?.keyboardSetUnicodeString(stringLength: slice.count, unicodeString: slice)
                post(down, pid: pid)
                let up = CGEvent(keyboardEventSource: src, virtualKey: 0, keyDown: false)
                up?.flags = []
                up?.keyboardSetUnicodeString(stringLength: slice.count, unicodeString: slice)
                post(up, pid: pid)
                i = end
            }
            pending.removeAll()
        }
        for ch in text {
            if isCancelled() { throw CancellationError() }
            if ch == "\n" || ch == "\r\n" || ch == "\r" {
                flush()
                press(KeyCombo(.special(.enter)), toPid: pid)
            } else if ch == "\t" {
                flush()
                press(KeyCombo(.special(.tab)), toPid: pid)
            } else {
                pending.append(contentsOf: Array(String(ch).utf16))
                if pending.count >= 20 { flush() }
                else { continue }
            }
            try await Task.sleep(for: .milliseconds(8))
        }
        flush()
    }

    static func press(_ combo: KeyCombo, toPid pid: pid_t? = nil) {
        guard let (code, mods) = combo.resolved(layout: KeyboardLayout.shared.lookup) else { return }
        var flags: CGEventFlags = []
        if mods.contains(.command) { flags.insert(.maskCommand) }
        if mods.contains(.shift) { flags.insert(.maskShift) }
        if mods.contains(.option) { flags.insert(.maskAlternate) }
        if mods.contains(.control) { flags.insert(.maskControl) }
        if mods.contains(.function) { flags.insert(.maskSecondaryFn) }
        // A private source keeps the user's held modifier keys out of background events.
        let src = pid == nil ? source() : CGEventSource(stateID: .privateState)
        let down = CGEvent(keyboardEventSource: src, virtualKey: code, keyDown: true)
        down?.flags = flags
        post(down, pid: pid)
        let up = CGEvent(keyboardEventSource: src, virtualKey: code, keyDown: false)
        up?.flags = flags
        post(up, pid: pid)
    }
}

/// Finds which key produces a character in the user's current keyboard layout,
/// so "cmd+z" hits Z on a German keyboard too.
final class KeyboardLayout: @unchecked Sendable {
    static let shared = KeyboardLayout()
    private let lock = NSLock()
    private var cache: [Character: (UInt16, Bool)] = [:]
    private var layoutID: String?

    func lookup(_ c: Character) -> (UInt16, Bool)? {
        lock.withLock {
            let current = Self.currentLayoutID()
            if current != layoutID {
                cache = Self.buildMap()
                layoutID = current
            }
            return cache[c]
        }
    }

    private static func currentLayoutID() -> String? {
        guard let src = TISCopyCurrentKeyboardLayoutInputSource()?.takeRetainedValue(),
              let ptr = TISGetInputSourceProperty(src, kTISPropertyInputSourceID) else { return nil }
        return Unmanaged<CFString>.fromOpaque(ptr).takeUnretainedValue() as String
    }

    private static func buildMap() -> [Character: (UInt16, Bool)] {
        guard let src = TISCopyCurrentKeyboardLayoutInputSource()?.takeRetainedValue(),
              let ptr = TISGetInputSourceProperty(src, kTISPropertyUnicodeKeyLayoutData) else { return [:] }
        let data = Unmanaged<CFData>.fromOpaque(ptr).takeUnretainedValue() as Data
        var map: [Character: (UInt16, Bool)] = [:]
        data.withUnsafeBytes { raw in
            guard let layout = raw.baseAddress?.assumingMemoryBound(to: UCKeyboardLayout.self) else { return }
            for shift in [false, true] {
                for code in UInt16(0)..<UInt16(128) {
                    var dead: UInt32 = 0
                    var length = 0
                    var chars = [UniChar](repeating: 0, count: 4)
                    let modifiers: UInt32 = shift ? UInt32(shiftKey >> 8) & 0xFF : 0
                    let status = UCKeyTranslate(layout, code, UInt16(kUCKeyActionDown), modifiers,
                                                UInt32(LMGetKbdType()), OptionBits(1 << kUCKeyTranslateNoDeadKeysBit),
                                                &dead, 4, &length, &chars)
                    guard status == noErr, length > 0,
                          let s = String(utf16CodeUnits: chars, count: length).first else { continue }
                    // Skip keypad and special keys that also produce characters.
                    if (65...92).contains(code) || s.isWhitespace || s.unicodeScalars.first!.value < 32 { continue }
                    if map[s] == nil { map[s] = (code, shift) }
                }
            }
        }
        return map
    }
}

// MARK: - Apps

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

    /// Title of the focused window of an app: Accessibility first, then the window list
    /// (which only has titles with Screen Recording). nil if neither is allowed.
    static func windowTitle(pid: Int32) -> String? {
        if ComputerPermissions.accessibility {
            let app = AXUIElementCreateApplication(pid)
            var window: CFTypeRef?
            if AXUIElementCopyAttributeValue(app, kAXFocusedWindowAttribute as CFString, &window) == .success,
               let window, CFGetTypeID(window) == AXUIElementGetTypeID() {
                var title: CFTypeRef?
                // swiftlint:disable:next force_cast
                if AXUIElementCopyAttributeValue(window as! AXUIElement, kAXTitleAttribute as CFString, &title) == .success,
                   let t = title as? String, !t.isEmpty {
                    return t
                }
            }
        }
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
    static func resolve(_ raw: String, fileExists: (String) -> Bool = { FileManager.default.fileExists(atPath: $0) },
                        findApp: (String) -> URL? = { AppActions.findApplication($0) }) throws -> OpenTarget {
        let target = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !target.isEmpty else { throw ComputerError.invalid("open needs a target: an app name, a URL or a path.") }

        if let url = URL(string: target), let scheme = url.scheme, target.contains(":"),
           !target.hasPrefix("/"), scheme.count > 1, scheme.allSatisfy({ $0.isLetter || $0 == "+" || $0 == "-" || $0 == "." }) {
            if url.isFileURL {
                guard fileExists(url.path) else { throw notFound(url.path) }
                return url.pathExtension == "app" ? .application(url) : .file(url)
            }
            return .url(url)
        }
        if target.hasPrefix("/") || target.hasPrefix("~") || target.hasPrefix("./") {
            let path = (target as NSString).expandingTildeInPath
            guard fileExists(path) else { throw notFound(path) }
            let url = URL(fileURLWithPath: path)
            return url.pathExtension == "app" ? .application(url) : .file(url)
        }
        if let app = findApp(target) { return .application(app) }
        // A bare domain like "example.com" or "www.apple.com/de".
        if !target.contains(" "), let dot = target.firstIndex(of: "."), dot != target.startIndex,
           let tld = target[target.index(after: dot)...].split(separator: "/").first?.split(separator: ".").last,
           tld.count >= 2, tld.allSatisfy(\.isLetter), !target.hasSuffix(".app") {
            return .url(URL(string: "https://\(target)")!)
        }
        throw ComputerError(.notFound, "No app, file or website called \"\(target)\" was found on this Mac.",
                            hint: "Use list_apps to see open apps, give the full app name (for example \"Visual Studio Code\"), a bundle id, a full URL or an absolute path.")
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
    static func open(_ target: OpenTarget, background: Bool = false) async throws -> String {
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
