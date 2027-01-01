#if os(macOS)
import AcornBlob
import AcornFixtures
import AcornKit
import AppKit
import SwiftUI
import Testing
@testable import AcornUI

extension Trait where Self == ConditionTrait {
    nonisolated static var alone: Self { .enabled(if: Steady.isAlone, "Needs a program of its own: apple/Tools/test.sh") }
}

@MainActor
enum Steady {
    nonisolated static var isAlone: Bool { ProcessInfo.processInfo.environment["ACORN_ALONE"] == "1" }

    nonisolated final class Traffic: @unchecked Sendable {
        private let lock = NSLock()
        private var open = 0, ended = 0

        func begin() { lock.withLock { open += 1 } }
        func end() { lock.withLock { open -= 1; ended += 1 } }
        var state: (open: Int, ended: Int) { lock.withLock { (open, ended) } }
    }

    nonisolated static let traffic = Traffic()

    nonisolated struct Transport: HTTPTransport {
        var fresh = false

        func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
            Steady.traffic.begin()
            defer { Steady.traffic.end() }
            if let url = request.url, url.path == "/api/approval-settings" {
                return (Data(#"{"waitSeconds":86400}"#.utf8), HTTPURLResponse(url: url, statusCode: 200, httpVersion: nil, headerFields: nil)!)
            }
            let (data, response) = try await FixtureTransport(fresh: fresh).send(request)
            guard let text = String(data: data, encoding: .utf8) else { return (data, response) }
            return (Data(text.replacingOccurrences(of: "\"2026-", with: "\"2024-").replacingOccurrences(of: "\"2027-", with: "\"2025-")
                    .replacingOccurrences(of: "\"lastCheckAt\"", with: "\"noLastCheckAt\"")
                    .replacingOccurrences(of: "\"lastChangeAt\"", with: "\"noLastChangeAt\"").utf8), response)
        }
    }

    static func app(fresh: Bool = false) async -> AppModel {
        let store = AcornStore(account: Fixtures.account, transport: Transport(fresh: fresh))
        await Fixtures.load(store)
        return AppModel(store: store)
    }

    /// The settings of this program from here on. They go into the domain of
    /// the launch arguments, which wins over what is saved, also over what
    /// another test program saves in the meantime.
    static func settle(theme: AcornTheme, textScale: Int = 100) {
        UserDefaults.standard.setVolatileDomain([
            AcornTheme.key: theme.rawValue, TextScale.key: textScale, "appearance": AppearanceMode.system.rawValue,
            ThreadDisplay.key: ThreadDisplay().rawValue, ThreadWidth.key: ThreadWidth.normal.rawValue, FileListing.key: FileListing().rawValue,
            RoutineLayout.key: RoutineLayout.list.rawValue, SendKey.storageKey: SendKey.return.rawValue, CustomShortcuts.key: CustomShortcuts().rawValue,
            "usage.range": UsageRange.week.rawValue, "chatList.hidden": false,
            "AppleShowScrollBars": "WhenScrolling", "AppleAccentColor": 4, "AppleLocale": "en_US", "AppleLanguages": ["en-US"],
        ], forName: UserDefaults.argumentDomain)
        AcornTheme.current = theme
        TextScale.current = CGFloat(textScale) / 100
        AcornContrast.forced = false
    }

    static func leave() {
        UserDefaults.standard.setVolatileDomain([:], forName: UserDefaults.argumentDomain)
        AcornTheme.current = .acorn
        TextScale.current = 1
        AcornContrast.forced = nil
    }

    final class Window: NSWindow {
        override var backingScaleFactor: CGFloat { 1 }
    }

    static func window(_ view: some View, size: CGSize, dark: Bool) -> Window {
        _ = NSApplication.shared
        let host = NSHostingView(rootView: view
            .environment(\._accessibilityReduceMotion, true)
            .environment(\.displayScale, 1)
            .environment(\.colorScheme, dark ? .dark : .light)
            .frame(width: size.width, height: size.height, alignment: .top)
            .background { AcornTheme.current.isTranslucent ? (dark ? Color.rgb(0x222834) : Color.rgb(0xDCE6F2)) : AcornColor.canvas })
        host.frame = CGRect(origin: .zero, size: size)
        let window = Window(contentRect: host.frame, styleMask: [.borderless], backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        window.colorSpace = .sRGB
        window.appearance = NSAppearance(named: dark ? .darkAqua : .aqua)
        window.contentView = host
        host.layoutSubtreeIfNeeded()
        return window
    }

    private final class Watch {
        var idle = 0
        var asleepSince = ContinuousClock.now
        var seen = (idle: 0, ended: -1)
    }

    static func rest(_ traffic: Traffic = Steady.traffic) async throws {
        let watch = Watch()
        let moments: CFRunLoopActivity = [.beforeWaiting, .afterWaiting]
        let observer = CFRunLoopObserverCreateWithHandler(nil, moments.rawValue, true, .max) { _, moment in
            if moment == .beforeWaiting { watch.asleepSince = .now } else if ContinuousClock.now - watch.asleepSince > .milliseconds(1) { watch.idle += 1 }
        }
        CFRunLoopAddObserver(CFRunLoopGetMain(), observer, .commonModes)
        defer { CFRunLoopRemoveObserver(CFRunLoopGetMain(), observer, .commonModes) }
        try await until("the app has nothing left to do") {
            let now = traffic.state
            guard now.open == 0, now.ended == watch.seen.ended else {
                watch.seen = (watch.idle, now.ended)
                return false
            }
            return watch.idle > watch.seen.idle + 1
        }
    }

    static func fields(in view: NSView) -> [NSView] {
        if view is NSTextField || (view as? NSScrollView)?.documentView is NSTextView { return [view] }
        return view.subviews.flatMap(fields)
    }

    static func measureFieldsAgain(in window: Window) {
        guard let host = window.contentView else { return }
        for field in fields(in: host) {
            field.invalidateIntrinsicContentSize()
            field.superview?.needsLayout = true
        }
        host.needsLayout = true
        host.layoutSubtreeIfNeeded()
    }

    static func picture(of window: Window) -> Picture? {
        guard let host = window.contentView else { return nil }
        host.layoutSubtreeIfNeeded()
        let selections = SelectionStandIn.replaceSelections(in: host)
        defer { for s in selections { s.giveBack() } }
        let w = Int(host.bounds.width), h = Int(host.bounds.height)
        guard let rep = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: w, pixelsHigh: h, bitsPerSample: 8, samplesPerPixel: 4, hasAlpha: true,
                                         isPlanar: false, colorSpaceName: .deviceRGB, bytesPerRow: w * 4, bitsPerPixel: 32)?.retagging(with: .sRGB) else { return nil }
        rep.size = host.bounds.size
        host.cacheDisplay(in: host.bounds, to: rep)
        return rep.cgImage.flatMap(Picture.init)
    }

    private final class SelectionStandIn: NSView {
        private let system: NSVisualEffectView

        private init(for system: NSVisualEffectView) {
            self.system = system
            super.init(frame: system.frame)
            system.superview?.addSubview(self, positioned: .below, relativeTo: system)
            system.isHidden = true
        }

        required init?(coder: NSCoder) { nil }

        static func replaceSelections(in view: NSView) -> [SelectionStandIn] {
            if let system = view as? NSVisualEffectView, system.material == .selection, !system.isHidden { return [SelectionStandIn(for: system)] }
            return view.subviews.flatMap(replaceSelections)
        }

        func giveBack() {
            removeFromSuperview()
            system.isHidden = false
        }

        override func draw(_ dirtyRect: NSRect) {
            NSColor.unemphasizedSelectedContentBackgroundColor.setFill()
            NSBezierPath(roundedRect: bounds, xRadius: 8, yRadius: 8).fill()
        }
    }

    static var machine: String {
        let v = ProcessInfo.processInfo.operatingSystemVersion
        let c = ColorReading(Color(nsColor: .controlAccentColor))
        let accent = [c.red, c.green, c.blue, c.alpha].map { String(Int(($0 * 255).rounded())) }.joined(separator: ",")
        return """
        macOS \(v.majorVersion).\(v.minorVersion)
        dates \(Date(timeIntervalSince1970: 1_734_442_800).formatted(date: .abbreviated, time: .shortened))
        accent \(accent)
        scroll bars \(NSScroller.preferredScrollerStyle == .overlay ? "thin" : "wide")

        """
    }
}
#endif
