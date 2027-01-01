import AppKit

@MainActor public enum OffscreenWindow {
    public static let origin = NSPoint(x: -32000, y: -32000)
    public static let style: NSWindow.StyleMask = [.titled, .closable, .miniaturizable, .resizable, .fullSizeContentView]

    private static let exchange: Void = {
        let real = class_getInstanceMethod(NSWindow.self, #selector(NSWindow.constrainFrameRect(_:to:)))!
        let standIn = class_getInstanceMethod(NSWindow.self, #selector(NSWindow.staysWhereItIsPut(_:to:)))!
        method_exchangeImplementations(real, standIn)
    }()

    public static func keepsEveryWindowWhereItIsPut() { _ = exchange }

    public static func place(_ w: NSWindow, content: NSViewController, size: CGSize, toolbar: Bool) {
        keepsEveryWindowWhereItIsPut()
        w.styleMask = style
        w.contentViewController = content
        // Closed and replaced windows (settings tabs) must not be freed by
        // AppKit while Swift still holds them, nor animate on close.
        w.isReleasedWhenClosed = false
        w.animationBehavior = .none
        if toolbar {
            w.toolbar = NSToolbar(identifier: "main")
            w.toolbarStyle = .unified
            w.titleVisibility = .hidden
        }
        w.titlebarAppearsTransparent = toolbar
        w.setContentSize(size)
        w.setFrameOrigin(origin)
        w.orderBack(nil)
    }

    private typealias CaptureFn = @convention(c) (CGRect, UInt32, UInt32, UInt32) -> Unmanaged<CGImage>?

    public static func capture(_ w: NSWindow) -> CGImage? { capture(number: w.windowNumber) }

    public nonisolated static func capture(number: Int) -> CGImage? {
        guard let sym = dlsym(UnsafeMutableRawPointer(bitPattern: -2), "CGWindowListCreateImage") else { return nil }
        // CGRectNull + including window + bounds ignore framing, best resolution.
        return unsafeBitCast(sym, to: CaptureFn.self)(.null, 8, UInt32(number), 1 | 8)?.takeRetainedValue()
    }

    public nonisolated static func write(_ image: CGImage, to url: URL) throws {
        guard let data = NSBitmapImageRep(cgImage: image).representation(using: .png, properties: [:]) else { throw CocoaError(.fileWriteUnknown) }
        try data.write(to: url)
    }
}

private extension NSWindow {
    @objc dynamic func staysWhereItIsPut(_ frame: NSRect, to screen: NSScreen?) -> NSRect { frame }
}
