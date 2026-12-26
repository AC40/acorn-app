import Foundation

/// How the user set the app lock.
public struct AppLockSettings: Codable, Hashable, Sendable, HasDefaultValue {
    @Lenient public var isOn: Bool
    /// Seconds after leaving Acorn until it locks.
    @Lenient public var delaySeconds: Int
    /// Hide Acorn's content in the app switcher, notifications, widgets, the Live Activity and Spotlight.
    public var hides: Bool?
    /// Ask for the owner before a high-risk request is allowed. Also without the lock.
    @Lenient public var confirmsRisky: Bool

    public init(isOn: Bool = false, delay: AppLockDelay = .standard, hidesContent: Bool = true) {
        self.isOn = isOn
        delaySeconds = delay.rawValue
        hides = hidesContent
        confirmsRisky = false
    }

    public static var defaultValue: AppLockSettings { AppLockSettings() }

    public var delay: AppLockDelay {
        // A value from a newer app: never wait longer than it said.
        get { AppLockDelay(rawValue: delaySeconds) ?? AppLockDelay.allCases.last { $0.rawValue <= delaySeconds } ?? .now }
        set { delaySeconds = newValue.rawValue }
    }

    public var hidesContent: Bool {
        get { hides ?? true }
        set { hides = newValue }
    }

    /// Nothing outside the unlocked app may show names or text.
    public var hidesOutside: Bool { isOn && hidesContent }
}

public enum AppLockDelay: Int, CaseIterable, Identifiable, Sendable {
    case now = 0, minute = 60, fiveMinutes = 300, quarterHour = 900, hour = 3600

    public var id: Int { rawValue }

    /// On the Mac people go back and forth between apps all the time.
    public static var standard: AppLockDelay {
        #if os(macOS)
        .fiveMinutes
        #else
        .now
        #endif
    }

    public var title: String {
        switch self {
        case .now: String(localized: "Immediately")
        case .minute: String(localized: "After 1 Minute")
        case .fiveMinutes: String(localized: "After 5 Minutes")
        case .quarterHour: String(localized: "After 15 Minutes")
        case .hour: String(localized: "After 1 Hour")
        }
    }
}

/// When the user last had Acorn unlocked in front. All processes share it.
public struct AppLockMark: Codable, Hashable, Sendable {
    public var at: Date
    /// Seconds since the device started, sleep included. It cannot be set
    /// back, as the clock can.
    public var uptime: Double
    /// Acorn was left; else it was in front at that time.
    @Lenient public var left: Bool

    public init(at: Date = Date(), uptime: Double = AppLockMark.uptimeNow, left: Bool) {
        self.at = at
        self.uptime = uptime
        self.left = left
    }

    public static var uptimeNow: Double { Double(clock_gettime_nsec_np(CLOCK_MONOTONIC_RAW)) / 1e9 }
}

public enum AppLockPolicy {
    /// While Acorn is in front it writes the mark this often.
    public static let beat: TimeInterval = 30
    /// A mark of an app in front that is older than this comes from one that crashed.
    static let missedBeats: TimeInterval = 90

    /// Whether the user must unlock first.
    /// - appIsStarting: a new process of the app. The old one has ended, so Acorn was left.
    public static func needsUnlock(_ settings: AppLockSettings, mark: AppLockMark?, appIsStarting: Bool = false,
                                   now: Date = Date(), uptime: Double = AppLockMark.uptimeNow) -> Bool {
        guard settings.isOn else { return false }
        guard let mark else { return true }
        let byClock = now.timeIntervalSince(mark.at), byUptime = uptime - mark.uptime
        // The clock was set back, or the device started again.
        guard byClock >= -1, byUptime >= -1 else { return true }
        let away = max(byClock, byUptime)
        if !mark.left && !appIsStarting { return away >= Double(settings.delay.rawValue) + missedBeats }
        return away >= Double(settings.delay.rawValue)
    }
}

extension SharedSpace {
    public var isLocked: Bool { AppLockPolicy.needsUnlock(settings.lock, mark: read(.lastSeen)) }

    public func markSeen(left: Bool) { write(AppLockMark(left: left), to: .lastSeen) }
}
