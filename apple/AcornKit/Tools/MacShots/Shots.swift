import AcornKit
import AcornUI
import AppKit
import OffscreenWindow
import SwiftUI

enum WindowName: String, CaseIterable { case main, settings, settingsSheet, sheet, popover, chat, chatSheet, quick }

/// What the commands work on, and the pictures.
@MainActor enum Shots {
    static let net = SwitchTransport()
    static var app: AppModel!
    static var store: AcornStore!
    static var main: NSWindow!
    static var settings: NSWindow?
    static var chat: NSWindow?
    static var quick: NSWindow?
    /// Where the script is, with the files it names.
    static var folder = URL(fileURLWithPath: ".")
    static var out = URL(fileURLWithPath: ".")

    private(set) static var failures = 0
    static func failed(_ s: String) {
        failures += 1
        print("FAIL", s)
    }

    static func makeWindow(_ view: some View, size: CGSize, toolbar: Bool = false) -> NSWindow {
        let host = NSHostingController(rootView: view.environment(\.previewHandler) {
            print("preview", $0.lastPathComponent, (try? String(contentsOf: $0, encoding: .utf8))?.prefix(40) ?? "-")
        })
        host.sceneBridgingOptions = .all
        let w = ShotWindow(contentRect: NSRect(origin: OffscreenWindow.origin, size: size), styleMask: OffscreenWindow.style, backing: .buffered, defer: false)
        OffscreenWindow.place(w, content: host, size: size, toolbar: toolbar)
        return w
    }

    static func window(_ name: WindowName) throws -> NSWindow {
        let w: NSWindow? = switch name {
        case .main: main
        case .settings: settings
        case .settingsSheet: settings?.attachedSheet
        case .sheet: topSheet
        case .popover: main.childWindows?.last ?? NSApp.windows.last { $0.isVisible && String(describing: type(of: $0)).contains("Popover") }
        case .chat: chat
        case .chatSheet: chat?.attachedSheet
        case .quick: quick
        }
        guard let w else { throw Problem("the window \"\(name.rawValue)\" is not open") }
        return w
    }

    /// The sheet in front: a sheet can have its own.
    private static var topSheet: NSWindow? {
        var w = main.attachedSheet
        while let next = w?.attachedSheet { w = next }
        return w
    }

    /// Every view of a kind in a window's content.
    static func views<T: NSView>(_ type: T.Type, in w: NSWindow) -> [T] {
        func all(_ v: NSView) -> [T] { ((v as? T).map { [$0] } ?? []) + v.subviews.flatMap(all) }
        return w.contentView.map(all) ?? []
    }

    /// The texts of messages that show at least in part.
    static var textsOnScreen: [NSTextView] { views(NSTextView.self, in: main).filter { !$0.isEditable && !$0.visibleRect.isEmpty } }

    // MARK: Pictures

    /// Pictures of the main window every few milliseconds, kept in memory and
    /// written afterwards (a PNG takes about 400 ms).
    static func frames(_ name: String, count: Int, every ms: Int) async throws {
        var images: [CGImage] = []
        let start = Date()
        for _ in 0..<count {
            guard let image = OffscreenWindow.capture(main) else { throw Problem("the window server gives no picture") }
            images.append(image)
            try await Task.sleep(for: .milliseconds(ms))
        }
        let elapsed = Int(Date().timeIntervalSince(start) * 1000)
        for (i, image) in images.enumerated() { try OffscreenWindow.write(image, to: out.appendingPathComponent(String(format: "%@-%02d.png", name, i))) }
        print("frames", name, images.count, "in", elapsed, "ms")
    }

    static func shot(_ w: NSWindow, _ name: String) throws {
        var image = OffscreenWindow.capture(w)
        var how = "window server"
        // While the Mac is locked the window server draws no windows (all white or black).
        let locked = NSWorkspace.shared.frontmostApplication?.bundleIdentifier == "com.apple.loginwindow"
        if locked || image.map({ $0.width < 4 || isBlack($0) }) ?? true {
            how = "view cache"
            guard let view = w.contentView?.superview ?? w.contentView, let rep = view.bitmapImageRepForCachingDisplay(in: view.bounds) else { throw Problem("no picture of \(name)") }
            view.cacheDisplay(in: view.bounds, to: rep)
            image = rep.cgImage
        }
        guard let image else { throw Problem("no picture of \(name)") }
        try OffscreenWindow.write(image, to: out.appendingPathComponent(name + ".png"))
        print("shot", name + ".png", image.width, "x", image.height, "via", how)
    }

    private static func isBlack(_ image: CGImage) -> Bool {
        var pixels = [UInt8](repeating: 0, count: 32 * 32 * 4)
        guard let c = CGContext(data: &pixels, width: 32, height: 32, bitsPerComponent: 8, bytesPerRow: 128, space: CGColorSpaceCreateDeviceRGB(),
                                bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue) else { return false }
        c.draw(image, in: CGRect(x: 0, y: 0, width: 32, height: 32))
        return !pixels.enumerated().contains { $0.offset % 4 != 3 && $0.element > 2 }
    }
}
