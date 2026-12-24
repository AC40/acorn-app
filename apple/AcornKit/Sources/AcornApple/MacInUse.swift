#if os(macOS)
import AppKit

/// Tells the server whether someone is at this Mac, so that bots reach the
/// user elsewhere (Telegram) when nobody is. Bots can still use the Mac.
@MainActor
public final class MacInUse {
    /// Without a key or the pointer for this long, nobody is here.
    nonisolated static let idleLimit: TimeInterval = 5 * 60

    private let controller: AppleDataController
    private var timer: Timer?

    public init(_ controller: AppleDataController) {
        self.controller = controller
    }

    public func start() {
        guard timer == nil else { return }
        check()
        let t = Timer(timeInterval: 15, repeats: true) { [weak self] _ in MainActor.assumeIsolated { self?.check() } }
        t.tolerance = 5
        RunLoop.main.add(t, forMode: .common)
        timer = t
        // At once, not with the next tick: the Mac may sleep before it.
        let system = DistributedNotificationCenter.default(), workspace = NSWorkspace.shared.notificationCenter
        for (name, center, away) in [(Notification.Name("com.apple.screenIsLocked"), system as NotificationCenter, true),
                                     (Notification.Name("com.apple.screenIsUnlocked"), system, false),
                                     (NSWorkspace.willSleepNotification, workspace, true)] {
            center.addObserver(forName: name, object: nil, queue: .main) { [weak self] _ in
                MainActor.assumeIsolated { self?.controller.setAway(away) }
            }
        }
    }

    private func check() {
        let session = CGSessionCopyCurrentDictionary() as? [String: Any]
        let anyInput = CGEventType(rawValue: ~0)!
        controller.setAway(Self.isAway(idle: CGEventSource.secondsSinceLastEventType(.hidSystemState, eventType: anyInput),
                                       locked: session?["CGSSessionScreenIsLocked"] as? Bool ?? false,
                                       onConsole: session?[kCGSessionOnConsoleKey as String] as? Bool ?? true))
    }

    /// `onConsole` is false while another user of the Mac has the screen.
    nonisolated static func isAway(idle: TimeInterval, locked: Bool, onConsole: Bool) -> Bool {
        locked || !onConsole || idle >= idleLimit
    }
}
#endif
