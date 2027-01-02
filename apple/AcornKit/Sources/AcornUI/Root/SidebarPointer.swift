#if os(macOS)
import AppKit
import SwiftUI

struct SidebarPointer: NSViewRepresentable {
    var app: AppModel

    func makeNSView(context: Context) -> Place { Place(app: app) }

    func updateNSView(_ place: Place, context: Context) { place.app = app }

    static func dismantleNSView(_ place: Place, coordinator: ()) { place.app.pointerOverSidebar(false) }

    final class Place: NSView {
        var app: AppModel

        init(app: AppModel) {
            self.app = app
            super.init(frame: .zero)
            addTrackingArea(NSTrackingArea(rect: .zero, options: [.mouseEnteredAndExited, .activeAlways, .inVisibleRect], owner: self))
        }

        @available(*, unavailable) required init?(coder: NSCoder) { nil }

        override func hitTest(_ point: NSPoint) -> NSView? { nil }
        override func mouseEntered(with event: NSEvent) { app.pointerOverSidebar(true) }
        override func mouseExited(with event: NSEvent) { app.pointerOverSidebar(false) }

        override func viewDidHide() {
            super.viewDidHide()
            app.pointerOverSidebar(false)
        }

        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            if window == nil { app.pointerOverSidebar(false) }
        }
    }
}
#endif
