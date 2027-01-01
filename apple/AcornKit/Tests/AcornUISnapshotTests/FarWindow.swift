#if os(macOS)
import AppKit

class FarWindow: NSWindow {
    static let away = NSPoint(x: -32000, y: -32000)

    convenience init(size: CGSize, styleMask: NSWindow.StyleMask = [.titled]) {
        self.init(contentRect: NSRect(origin: Self.away, size: size), styleMask: styleMask, backing: .buffered, defer: false)
        isReleasedWhenClosed = false
        animationBehavior = .none
        alphaValue = 0
        setFrameOrigin(Self.away)
    }

    override var alphaValue: CGFloat {
        get { super.alphaValue }
        set { super.alphaValue = 0 }
    }

    override func constrainFrameRect(_ frameRect: NSRect, to screen: NSScreen?) -> NSRect { frameRect }
}

extension NSWindow {
    func orderUnseen() {
        alphaValue = 0
        setFrameOrigin(FarWindow.away)
        orderBack(nil)
    }
}

enum UnopenedPopovers {
    private static var windows: [FarWindow] = []

    private static let exchange: Void = {
        let real = class_getInstanceMethod(NSPopover.self, #selector(NSPopover.show(relativeTo:of:preferredEdge:)))!
        let standIn = class_getInstanceMethod(NSPopover.self, #selector(NSPopover.staysUnopened(relativeTo:of:preferredEdge:)))!
        method_exchangeImplementations(real, standIn)
    }()

    static func insteadOfPopovers() { _ = exchange }

    static func forget() {
        for window in windows {
            window.contentViewController = nil
            window.close()
        }
        windows = []
    }

    static var views: [NSView] { windows.compactMap(\.contentView) }

    fileprivate static func showUnseen(_ popover: NSPopover) {
        guard let content = popover.contentViewController else { return }
        let window = FarWindow(size: popover.contentSize, styleMask: [.borderless])
        window.contentViewController = content
        window.orderUnseen()
        windows.append(window)
    }
}

private extension NSPopover {
    @objc dynamic func staysUnopened(relativeTo rect: NSRect, of view: NSView, preferredEdge: NSRectEdge) { UnopenedPopovers.showUnseen(self) }
}
#endif
