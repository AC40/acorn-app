#if os(macOS)
import AcornBlob
import AcornFixtures
import AcornKit
import AppKit
import SwiftUI
import Testing
@testable import AcornUI

extension Trait where Self == ConditionTrait {
    /// For what changes the theme and the settings of the whole program.
    nonisolated static var alone: Self { .enabled(if: Steady.isAlone, "Needs a program of its own: apple/Tools/test.sh") }
}

/// A stage where a view looks the same on every run: old fixed times, no
/// motion, one pixel per point, sRGB, and settings that no other test and no
/// choice of the Mac's user can change. For checks that compare; pictures for
/// the eye are made by `Snapshot`.
@MainActor
enum Steady {
    /// This program runs one suite and nothing else (`ACORN_ALONE`, set by
    /// test.sh and pictures.sh), so the theme and the settings may change.
    nonisolated static var isAlone: Bool { ProcessInfo.processInfo.environment["ACORN_ALONE"] == "1" }

    /// The fixtures two years earlier. All their times are then so long ago
    /// that a screen writes a date with its year, and never "3 h ago".
    nonisolated struct Transport: HTTPTransport {
        var fresh = false

        func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
            // The accepted picture of the rules was drawn with this waiting time.
            if let url = request.url, url.path == "/api/approval-settings" {
                return (Data(#"{"waitSeconds":86400}"#.utf8), HTTPURLResponse(url: url, statusCode: 200, httpVersion: nil, headerFields: nil)!)
            }
            let (data, response) = try await FixtureTransport(fresh: fresh).send(request)
            guard let text = String(data: data, encoding: .utf8) else { return (data, response) }
            return (Data(text.replacingOccurrences(of: "\"2026-", with: "\"2024-").replacingOccurrences(of: "\"2027-", with: "\"2025-")
                    // Always shown as "2 years ago", which is not the same next year.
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
            // Of the Mac: thin scroll bars, a blue accent, American dates.
            "AppleShowScrollBars": "WhenScrolling", "AppleAccentColor": 4, "AppleLocale": "en_US", "AppleLanguages": ["en-US"],
        ], forName: UserDefaults.argumentDomain)
        AcornTheme.current = theme
        TextScale.current = CGFloat(textScale) / 100
        AcornContrast.forced = false
    }

    /// Back to what the other tests start with.
    static func leave() {
        UserDefaults.standard.setVolatileDomain([:], forName: UserDefaults.argumentDomain)
        AcornTheme.current = .acorn
        TextScale.current = 1
        AcornContrast.forced = nil
    }

    /// A window that is never on screen. A real one takes the pixels and the
    /// colours of the screen it is on.
    final class Window: NSWindow {
        override var backingScaleFactor: CGFloat { 1 }
    }

    /// Glass lies over one plain colour: the soft light of `GlassStandIn` makes a
    /// picture several times as large and shows nothing more.
    static func window(_ view: some View, size: CGSize, dark: Bool) -> Window {
        _ = NSApplication.shared
        let host = NSHostingView(rootView: view
            .environment(\._accessibilityReduceMotion, true)
            .environment(\.displayScale, 1)
            .environment(\.colorScheme, dark ? .dark : .light)
            // What is longer than the picture is cut at the bottom.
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

    static func picture(of window: Window) -> Picture? {
        guard let host = window.contentView else { return nil }
        host.layoutSubtreeIfNeeded()
        let w = Int(host.bounds.width), h = Int(host.bounds.height)
        guard let rep = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: w, pixelsHigh: h, bitsPerSample: 8, samplesPerPixel: 4, hasAlpha: true,
                                         isPlanar: false, colorSpaceName: .deviceRGB, bytesPerRow: w * 4, bitsPerPixel: 32)?.retagging(with: .sRGB) else { return nil }
        rep.size = host.bounds.size
        host.cacheDisplay(in: host.bounds, to: rep)
        return rep.cgImage.flatMap(Picture.init)
    }

    /// What decides how text and controls are drawn, besides Acorn.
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
