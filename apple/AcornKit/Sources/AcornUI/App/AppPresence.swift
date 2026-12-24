import Foundation
import Observation
#if canImport(UIKit)
import UIKit
#else
import AppKit
#endif

/// Whether someone can be reading: the app is in front. What arrives in an
/// open thread while it is not has not been seen.
@Observable
public final class AppPresence {
    public static let shared = AppPresence()

    public private(set) var isActive: Bool
    /// When the app last came to the front.
    @ObservationIgnored public private(set) var since = Date()
    /// Set by the screenshot tool, whose app is never in front.
    @ObservationIgnored private var forced = false

    private init() {
        #if os(macOS)
        isActive = NSApplication.shared.isActive
        let on = NSApplication.didBecomeActiveNotification, off = NSApplication.didResignActiveNotification
        #else
        isActive = UIApplication.shared.applicationState != .background
        // Not "resign active": that is also Control Centre over the open thread.
        let on = UIApplication.willEnterForegroundNotification, off = UIApplication.didEnterBackgroundNotification
        #endif
        for (name, active) in [(on, true), (off, false)] {
            NotificationCenter.default.addObserver(forName: name, object: nil, queue: .main) { [weak self] _ in
                MainActor.assumeIsolated {
                    guard let self, !self.forced else { return }
                    self.set(active)
                }
            }
        }
    }

    public func force(_ active: Bool) {
        forced = true
        set(active)
    }

    private func set(_ active: Bool) {
        guard active != isActive else { return }
        if active { since = Date() }
        isActive = active
    }
}
