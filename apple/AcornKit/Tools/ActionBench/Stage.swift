import AcornKit
import AcornUI
import SwiftUI

/// The app's real main view in a real window, and what of it is on screen.
/// On the Mac the window is far off screen in a process that never becomes
/// active, so it takes neither the pointer nor the keyboard.
#if os(macOS)
import AppKit

final class BenchWindow: NSWindow {
    // The views of a window that is not key take no text.
    override var isKeyWindow: Bool { true }
    override var canBecomeKey: Bool { true }
    override func constrainFrameRect(_ frame: NSRect, to screen: NSScreen?) -> NSRect { frame }
}

enum Stage {
    static var window: NSWindow!
    private static var settings: NSWindow?

    static func prepare() {
        // Copies go to a clipboard of our own, never to the user's.
        ComposerPasteboard.current = NSPasteboard(name: .init("acorn-action-bench"))
    }

    static func show(_ app: AppModel) {
        let old = window
        window = make(AcornRootView().environment(app).frame(minWidth: 640, minHeight: 480), CGSize(width: 1240, height: 820), toolbar: true)
        app.openSettingsWindow = { settings = make(MacSettingsView().environment(app), CGSize(width: 940, height: 600), toolbar: false) }
        old?.close()
    }

    private static func make(_ view: some View, _ size: CGSize, toolbar: Bool) -> NSWindow {
        let host = NSHostingController(rootView: view)
        host.sceneBridgingOptions = .all
        let w = BenchWindow(contentRect: NSRect(origin: NSPoint(x: -32000, y: -32000), size: size),
                            styleMask: [.titled, .closable, .miniaturizable, .resizable, .fullSizeContentView], backing: .buffered, defer: false)
        w.contentViewController = host
        w.isReleasedWhenClosed = false
        w.animationBehavior = .none
        if toolbar {
            w.toolbar = NSToolbar(identifier: "main")
            w.toolbarStyle = .unified
            w.titleVisibility = .hidden
            w.titlebarAppearsTransparent = true
        }
        w.setContentSize(size)
        w.setFrameOrigin(NSPoint(x: -32000, y: -32000))
        w.orderBack(nil)
        return w
    }

    /// Draws what changed now, as the next frame would.
    static func frame() {
        for w in [window, settings, window?.attachedSheet].compactMap({ $0 }) {
            w.contentView?.superview?.layoutSubtreeIfNeeded()
            w.displayIfNeeded()
        }
        CATransaction.flush()
    }

    static func views<V: NSView>(_: V.Type, in w: NSWindow? = nil) -> [V] {
        func walk(_ v: NSView) -> [V] { ((v as? V).map { [$0] } ?? []) + v.subviews.filter { !$0.isHidden }.flatMap(walk) }
        return (w ?? window)?.contentView?.superview.map(walk) ?? []
    }

    /// The question is asked after each frame and is part of the time taken:
    /// it looks from the end, where new messages are, and stops at the first hit.
    static func shows(_ text: String) -> Bool {
        func look(_ v: NSView) -> Bool {
            if v.isHidden { return false }
            if let t = v as? NSTextView { return !t.isEditable && t.textStorage?.mutableString.range(of: text, options: .literal).location != NSNotFound }
            return v.subviews.reversed().contains(where: look)
        }
        return window?.contentView.map(look) ?? false
    }
    /// The end of a thread is on screen.
    static func showsEnd(of thread: String) -> Bool { shows(BenchHome.lastLine(thread)) }
    /// This page has taken the place of a chat. The title of a window off
    /// screen stays the first one, so the message field tells: only a chat has one.
    static func shows(page _: String) -> Bool { message == nil }
    static var listIsShown: Bool { views(NSTableView.self).contains { $0.numberOfRows > 10 && $0.rows(in: $0.visibleRect).length > 5 } }
    static var settingsAreShown: Bool { settings.map { !views(NSTableView.self, in: $0).isEmpty || views(NSScrollView.self, in: $0).count > 1 } ?? false }
    static func closeSettings() { settings?.close(); settings = nil }

    // MARK: Typing

    static var message: NSTextView? { views(NSTextView.self).first { $0.isEditable && !$0.isFieldEditor } }
    /// How much stands in the message field.
    static var typed: Int { message?.string.count ?? 0 }
    /// The thread lies under the details beside it, and the field makes room for them.
    static var messageWidth: CGFloat { message?.frame.width ?? 0 }
    static func type(_ s: String) {
        guard let view = message else { return Actions.fail("no message field") }
        if window.firstResponder !== view { window.makeFirstResponder(view) }
        view.insertText(s, replacementRange: view.selectedRange())
    }
    static func pressReturn() -> Bool {
        guard let view = message else { return false }
        // The key itself, to the field: the app reads it before it is a command.
        guard let key = NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: [], timestamp: ProcessInfo.processInfo.systemUptime, windowNumber: window.windowNumber,
                                         context: nil, characters: "\r", charactersIgnoringModifiers: "\r", isARepeat: false, keyCode: 36) else { return false }
        view.keyDown(with: key)
        return true
    }
    /// Sending did it.
    static func clearMessage() {}

    /// Fields of one line, such as the one to find in a chat.
    static var textFields: Int { views(NSTextField.self).count { $0.isEditable } }
    static var searchField: NSTextField? { views(NSTextField.self).first { $0.isEditable && $0.superview != nil && $0.frame.width > 300 } }
    static var searched: Int { (searchField?.currentEditor()?.string ?? searchField?.stringValue)?.count ?? 0 }
    static func typeInSearch(_ s: String) {
        guard let f = searchField else { return Actions.fail("no search field") }
        if f.currentEditor() == nil { window.makeFirstResponder(f) }
        (f.currentEditor() as? NSTextView)?.insertText(s, replacementRange: NSRange(location: NSNotFound, length: 0))
    }

    // MARK: Scrolling

    /// The scroll view of the open thread: the one with the most in it.
    static var thread: NSScrollView? { views(NSScrollView.self).max { ($0.documentView?.frame.height ?? 0) < ($1.documentView?.frame.height ?? 0) } }
    static func scroll(by d: CGFloat) {
        guard let s = thread else { return }
        let clip = s.contentView
        clip.scroll(to: CGPoint(x: 0, y: max(-clip.contentInsets.top, clip.bounds.origin.y + d)))
        s.reflectScrolledClipView(clip)
    }
    static var threadBottom: CGFloat { thread?.contentInsets.bottom ?? 0 }
    static var threadHeight: CGFloat { thread?.documentView?.frame.height ?? 0 }
}
#else
import UIKit

enum Stage {
    static var window: UIWindow!

    static func prepare() {}

    static func show(_ app: AppModel) {
        window.rootViewController = UIHostingController(rootView: AcornRootView().environment(app))
        window.makeKeyAndVisible()
    }

    /// Draws what changed now, as the next frame would.
    static func frame() {
        window.layoutIfNeeded()
        CATransaction.flush()
    }

    static func views<V: UIView>(_: V.Type) -> [V] {
        func walk(_ v: UIView) -> [V] { ((v as? V).map { [$0] } ?? []) + v.subviews.filter { !$0.isHidden }.flatMap(walk) }
        return window.map(walk) ?? []
    }

    /// Messages are SwiftUI texts here, which no view tells of: the thread is
    /// there when its page has rows and stands at their end.
    static func showsEnd(of thread: String) -> Bool {
        guard let s = self.thread, s.window != nil, s.contentSize.height > s.bounds.height * 1.5 else { return false }
        return s.contentSize.height + s.adjustedContentInset.bottom - s.contentOffset.y - s.bounds.height < 60
    }
    static var listIsShown: Bool { views(UICollectionView.self).contains { $0.visibleCells.count > 5 } }
    /// The stacks of pages in the window; the one of a sheet comes last.
    private static var stacks: [UINavigationController] {
        func walk(_ c: UIViewController) -> [UINavigationController] {
            ((c as? UINavigationController).map { [$0] } ?? []) + (c.children + [c.presentedViewController].compactMap { $0 }).flatMap(walk)
        }
        return (window.rootViewController.map(walk) ?? []).filter { $0.viewIfLoaded?.window != nil }
    }
    /// The page with this title is on show.
    static func shows(page title: String) -> Bool { stacks.last?.topViewController?.navigationItem.title == title }
    /// How many pages lie over each other.
    static var depth: Int { stacks.last?.viewControllers.count ?? 0 }
    static func closeSettings() {}

    // MARK: Typing

    static var message: UITextView? { views(UITextView.self).first { $0.isEditable } }
    /// How much stands in the message field.
    static var typed: Int { message?.text.count ?? 0 }
    static func type(_ s: String) {
        guard let view = message else { return Actions.fail("no message field") }
        if !view.isFirstResponder { view.becomeFirstResponder() }
        view.insertText(s)
    }
    /// Sending is a button here.
    static func pressReturn() -> Bool { false }
    static func clearMessage() {
        guard let view = message, let all = view.textRange(from: view.beginningOfDocument, to: view.endOfDocument) else { return }
        view.replace(all, withText: "")
    }

    /// Fields of one line, such as the one to find in a chat.
    static var textFields: Int { views(UITextField.self).count }
    static var searchField: UISearchTextField? { views(UISearchTextField.self).first }
    static var searched: Int { searchField?.text?.count ?? 0 }
    static func typeInSearch(_ s: String) {
        guard let f = searchField else { return Actions.fail("no search field") }
        f.insertText(s)
    }

    // MARK: Scrolling

    static var thread: UIScrollView? { views(UIScrollView.self).filter { !($0 is UITextView || $0 is UICollectionView) && $0.contentSize.width <= $0.bounds.width + 1 }.max { $0.contentSize.height < $1.contentSize.height } }
    static func scroll(by d: CGFloat) {
        guard let s = thread else { return }
        s.contentOffset.y = max(-s.adjustedContentInset.top, s.contentOffset.y + d)
    }
    static var threadBottom: CGFloat { thread?.adjustedContentInset.bottom ?? 0 }
    static var threadHeight: CGFloat { thread?.contentSize.height ?? 0 }
}
#endif
