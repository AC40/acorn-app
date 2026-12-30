#if os(macOS)
import AppKit
import SwiftUI

extension View {
    func tileMenu<Items: View>(radius: CGFloat, @ViewBuilder items: @escaping () -> Items) -> some View {
        modifier(TileMenu(radius: radius, items: items))
    }
}

private struct TileMenu<Items: View>: ViewModifier {
    var radius: CGFloat
    @ViewBuilder var items: () -> Items
    @State private var isOpen = false

    func body(content: Content) -> some View {
        content
            .steadyMenu(items: items)
            .acornOutline(radius: radius, stroke: isOpen ? AcornColor.accent : .clear, lineWidth: 2)
            .overlay { TileMenuArea(isOpen: $isOpen, items: items).accessibilityHidden(true) }
    }
}

private struct TileMenuArea<Items: View>: NSViewRepresentable {
    @Binding var isOpen: Bool
    @ViewBuilder var items: () -> Items

    func makeNSView(context: Context) -> TileMenuView { TileMenuView() }

    func updateNSView(_ view: TileMenuView, context: Context) {
        let environment = context.environment
        view.makeMenu = { NSHostingMenu(rootView: SteadyItems(items: items).environment(\.self, environment)) }
        view.onOpenChange = { isOpen = $0 }
    }
}

final class TileMenuView: NSView {
    var makeMenu: (() -> NSMenu)?
    var onOpenChange: ((Bool) -> Void)?

    var currentEvent: () -> NSEvent? = { NSApp.currentEvent }
    private var controlClicks: Any?

    override func hitTest(_ point: NSPoint) -> NSView? { currentEvent()?.type == .rightMouseDown ? super.hitTest(point) : nil }

    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        if let controlClicks { NSEvent.removeMonitor(controlClicks) }
        controlClicks = window == nil ? nil : NSEvent.addLocalMonitorForEvents(matching: .leftMouseDown) { [weak self] event in
            guard let self, takesFromList(event) else { return event }
            rightMouseDown(with: event)
            return nil
        }
    }

    func takesFromList(_ event: NSEvent) -> Bool {
        guard event.type == .leftMouseDown, event.modifierFlags.contains(.control), let window, event.window === window,
              bounds.intersection(visibleRect).contains(convert(event.locationInWindow, from: nil)), let list = enclosingList, let frame = window.contentView?.superview else { return false }
        return frame.hitTest(event.locationInWindow)?.isDescendant(of: list) == true
    }

    private var enclosingList: NSTableView? {
        var view = superview
        while let v = view, !(v is NSTableView) { view = v.superview }
        return view as? NSTableView
    }

    override func menu(for event: NSEvent) -> NSMenu? { makeMenu?() }

    override func willOpenMenu(_ menu: NSMenu, with event: NSEvent) {
        super.willOpenMenu(menu, with: event)
        onOpenChange?(true)
    }

    override func didCloseMenu(_ menu: NSMenu, with event: NSEvent?) {
        super.didCloseMenu(menu, with: event)
        onOpenChange?(false)
    }
}
#endif
