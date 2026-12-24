import AcornKit
import SwiftUI

/// Puts the lock screen over all of the app's windows, sheets included, and
/// tells the lock when the user leaves Acorn and comes back.
///
/// What is behind it must be gone for VoiceOver and every other reader of the
/// screen's contents too, not only out of sight. "Modal" does not do that: it
/// counts only within one window (iPhone) or not at all (Mac).
@MainActor
public final class LockCover {
    let lock: AppLock
    private var observers: [NSObjectProtocol] = []

    public init(lock: AppLock) {
        self.lock = lock
    }

    /// Follows the lock's state: registers itself again on each change.
    private func track() {
        withObservationTracking {
            _ = (lock.isLocked, lock.isCovered)
        } onChange: { [weak self] in
            // In the same turn of the run loop: the app switcher's picture is taken soon after.
            RunLoop.main.perform { MainActor.assumeIsolated { self?.track() } }
        }
        update()
    }

    private func on(_ name: Notification.Name, _ center: NotificationCenter = .default, _ work: @escaping @MainActor () -> Void) {
        observers.append(center.addObserver(forName: name, object: nil, queue: .main) { _ in MainActor.assumeIsolated { work() } })
    }

    #if os(iOS)
    private var windows: [ObjectIdentifier: UIWindow] = [:]
    /// A cover that stands for the lock screen, not only for the app switcher.
    private var showsLock = false
    /// The windows behind the cover, whose contents no reader gets.
    private let silenced = NSHashTable<UIWindow>.weakObjects()

    public func start() {
        let lock = lock
        on(UIApplication.willResignActiveNotification) { [weak self] in lock.resigned(); self?.update() }
        on(UIApplication.didEnterBackgroundNotification) { [weak self] in lock.left(); self?.update() }
        on(UIApplication.willEnterForegroundNotification) { [weak self] in lock.returned(); self?.update() }
        on(UIApplication.didBecomeActiveNotification) { [weak self] in
            lock.returned()
            self?.update()
            Task { await lock.unlockIfWanted() }
        }
        on(UIScene.willConnectNotification) { [weak self] in self?.update() }
        on(UIScene.didActivateNotification) { [weak self] in self?.update() }
        // A window that opens behind the cover.
        on(UIWindow.didBecomeVisibleNotification) { [weak self] in self?.silence() }
        track()
    }

    private func update() {
        let covers = lock.isLocked || lock.isCovered
        guard covers else {
            for w in windows.values {
                // Fades: the content was only covered, never gone.
                UIView.animate(withDuration: 0.18) { w.alpha = 0 } completion: { _ in w.isHidden = true }
            }
            windows = [:]
            let hadLock = showsLock
            showsLock = false
            for w in silenced.allObjects { w.accessibilityElementsHidden = false }
            silenced.removeAllObjects()
            if hadLock { UIAccessibility.post(notification: .screenChanged, argument: nil) }
            return
        }
        for case let scene as UIWindowScene in UIApplication.shared.connectedScenes {
            let id = ObjectIdentifier(scene)
            if let w = windows[id], showsLock == lock.isLocked { w.isHidden = false; continue }
            // The keyboard is in a window of its own, over this one.
            for w in scene.windows { w.endEditing(true) }
            let host = UIHostingController(rootView: AppLockScreen(lock: lock, isCover: !lock.isLocked).acornThemed().modifier(AppearanceFollower()))
            if let w = windows[id] { w.rootViewController = host; continue }
            let w = UIWindow(windowScene: scene)
            w.windowLevel = .alert + 1
            w.rootViewController = host
            windows[id] = w
            w.isHidden = false
        }
        silence()
        // VoiceOver goes on in the lock screen.
        if lock.isLocked, !showsLock { UIAccessibility.post(notification: .screenChanged, argument: nil) }
        showsLock = lock.isLocked
    }

    private func silence() {
        guard !windows.isEmpty else { return }
        for case let scene as UIWindowScene in UIApplication.shared.connectedScenes {
            for w in scene.windows where w !== windows[ObjectIdentifier(scene)] && !w.accessibilityElementsHidden {
                w.accessibilityElementsHidden = true
                silenced.add(w)
            }
        }
    }
    #else
    private struct Covered {
        weak var window: NSWindow?
        var view: NSView
        var title: String
        /// What was visible behind it.
        var hidden: [NSView] = []
    }
    private var covers: [ObjectIdentifier: Covered] = [:]

    public func start() {
        let lock = lock
        on(NSApplication.didResignActiveNotification) { lock.left() }
        on(NSApplication.didBecomeActiveNotification) {
            lock.returned()
            Task { await lock.unlockIfWanted() }
        }
        // The screen went off or the Mac was locked while Acorn was in front.
        let workspace = NSWorkspace.shared.notificationCenter
        on(NSWorkspace.screensDidSleepNotification, workspace) { lock.left() }
        on(NSWorkspace.sessionDidResignActiveNotification, workspace) { lock.left() }
        on(Notification.Name("com.apple.screenIsLocked"), DistributedNotificationCenter.default()) { lock.left() }
        for (name, center) in [(NSWorkspace.screensDidWakeNotification, workspace), (NSWorkspace.sessionDidBecomeActiveNotification, workspace),
                               (Notification.Name("com.apple.screenIsUnlocked"), DistributedNotificationCenter.default())] {
            on(name, center) { if NSApp.isActive { lock.returned() } }
        }
        // A window that opens while Acorn is locked.
        on(NSWindow.didBecomeKeyNotification) { [weak self] in self?.update() }
        on(NSWindow.didUpdateNotification) { [weak self] in
            guard let self, self.lock.isLocked else { return }
            self.update()
        }
        track()
    }

    private func update() {
        guard lock.isLocked else {
            for c in covers.values {
                c.view.removeFromSuperview()
                for v in c.hidden { v.isHidden = false }
                c.window?.title = c.title
            }
            covers = [:]
            return
        }
        for window in NSApp.windows where covers[ObjectIdentifier(window)] == nil { cover(window) }
        for (id, c) in covers where c.window == nil { covers[id] = nil }
        for id in covers.keys { hideBehind(id) }
    }

    /// Hides the window's content and its bars: the toolbar has the bot's name.
    /// Again on each change, as the system and SwiftUI add views and set the
    /// title. ⌘W and ⌘M work without the bars.
    private func hideBehind(_ id: ObjectIdentifier) {
        guard var c = covers[id], let window = c.window, let frame = c.view.superview else { return }
        var behind = frame.subviews.filter { $0 !== c.view }
        // Popovers have a window of their own, over this one. (Sheets are covered themselves.)
        behind += (window.childWindows ?? []).filter { !$0.styleMask.contains(.titled) }.compactMap(\.contentView)
        for v in behind where !v.isHidden {
            v.isHidden = true
            c.hidden.append(v)
        }
        if window.title != Self.title {
            c.title = window.title
            window.title = Self.title
        }
        covers[id] = c
    }

    private static let title = "Acorn"

    /// Covers one window, its title bar with the bot's name included.
    func cover(_ window: NSWindow) {
        // The menu bar's small window locks itself (`MenuBarContent`), and
        // the system's own panels show nothing of Acorn.
        guard window.styleMask.contains(.titled) || window.isSheet, !(window is NSOpenPanel), !(window is NSSavePanel),
              let frame = window.contentView?.superview else { return }
        let sheet = window.isSheet
        let host = NSHostingView(rootView: AppLockScreen(lock: lock, isCover: sheet).acornThemed().modifier(AppearanceFollower()))
        host.frame = frame.bounds
        host.autoresizingMask = [.width, .height]
        // Its content takes no keys, no clicks and no VoiceOver, and keeps its state.
        window.makeFirstResponder(nil)
        covers[ObjectIdentifier(window)] = Covered(window: window, view: host, title: window.title)
        frame.addSubview(host, positioned: .above, relativeTo: nil)
        hideBehind(ObjectIdentifier(window))
    }
    #endif
}

/// The light or dark side chosen in Acorn's settings.
struct AppearanceFollower: ViewModifier {
    @AppStorage("appearance") private var appearance: AppearanceMode = .system
    func body(content: Content) -> some View { content.preferredColorScheme(appearance.colorScheme) }
}
