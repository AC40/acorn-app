#if os(macOS)
import AppKit
import SwiftUI

extension View {
    /// The smallest main window. In place of `.frame(minWidth:)`, which must
    /// never stand around the window's split view.
    ///
    /// When the sidebar opens, AppKit wants the window's minimum and the
    /// sidebar's width together. In a window with less than that (640 + 268
    /// points) the split view grew out of the window at both sides: the sidebar
    /// slid in half, stood still, and jumped to its place. So the width holds
    /// only while the window is resized by hand. At other times the window's
    /// minimum is that of the page (`MacMainView.pageMinWidth`).
    public func mainWindowMinimum() -> some View {
        frame(minHeight: MainWindowMinimum.size.height).background { MainWindowMinimum() }
    }
}

struct MainWindowMinimum: NSViewRepresentable {
    static let size = CGSize(width: 640, height: 480)

    func makeNSView(context: Context) -> Probe { Probe() }
    func updateNSView(_ view: Probe, context: Context) {}

    final class Probe: NSView {
        private var watch: NSKeyValueObservation?
        /// The page's own minimum, for when the edge is let go.
        private var before: CGFloat?

        override func viewWillMove(toWindow new: NSWindow?) {
            super.viewWillMove(toWindow: new)
            end()
            NotificationCenter.default.removeObserver(self)
        }

        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            guard let window else { return }
            NotificationCenter.default.addObserver(self, selector: #selector(begin), name: NSWindow.willStartLiveResizeNotification, object: window)
            NotificationCenter.default.addObserver(self, selector: #selector(end), name: NSWindow.didEndLiveResizeNotification, object: window)
        }

        @objc private func begin() {
            guard let window, watch == nil else { return }
            before = window.contentMinSize.width
            hold(window)
            // SwiftUI sets the page's minimum again with each new layout.
            watch = window.observe(\.contentMinSize) { [weak self] window, _ in MainActor.assumeIsolated { self?.hold(window) } }
        }

        private func hold(_ window: NSWindow) {
            if window.contentMinSize.width < MainWindowMinimum.size.width { window.contentMinSize.width = MainWindowMinimum.size.width }
        }

        @objc private func end() {
            watch = nil
            if let before { window?.contentMinSize.width = before }
            before = nil
        }
    }
}
#endif
