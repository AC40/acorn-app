import Foundation

public struct AppLockSettings: Codable, Hashable, Sendable, HasDefaultValue {
    @Lenient public var isOn: Bool
    @Lenient public var delaySeconds: Int
    public var hides: Bool?
    @Lenient public var confirmsRisky: Bool

    public init(isOn: Bool = false, delay: AppLockDelay = .standard, hidesContent: Bool = true) {
        self.isOn = isOn
        delaySeconds = delay.rawValue
        hides = hidesContent
        confirmsRisky = false
    }

    public static var defaultValue: AppLockSettings { AppLockSettings() }

    public var delay: AppLockDelay {
        get { AppLockDelay(rawValue: delaySeconds) ?? AppLockDelay.allCases.last { $0.rawValue <= delaySeconds } ?? .now }
        set { delaySeconds = newValue.rawValue }
    }

    public var hidesContent: Bool {
        get { hides ?? true }
        set { hides = newValue }
    }

    public var hidesOutside: Bool { isOn && hidesContent }
}

public enum AppLockDelay: Int, CaseIterable, Identifiable, Sendable {
    case now = 0, minute = 60, fiveMinutes = 300, quarterHour = 900, hour = 3600

    public var id: Int { rawValue }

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

public struct AppLockMark: Codable, Hashable, Sendable, TokenFreeContent {
    public var at: Date
    public var uptime: Double
    @Lenient public var left: Bool

    public init(at: Date = Date(), uptime: Double = AppLockMark.uptimeNow, left: Bool) {
        self.at = at
        self.uptime = uptime
        self.left = left
    }

    public static var uptimeNow: Double { Double(clock_gettime_nsec_np(CLOCK_MONOTONIC_RAW)) / 1e9 }
}

public enum AppLockPolicy {
    public static let beat: TimeInterval = 30
    static let missedBeats: TimeInterval = 3 * beat

    public static func needsUnlock(_ settings: AppLockSettings, mark: AppLockMark?, appIsStarting: Bool = false,
                                   now: Date = Date(), uptime: Double = AppLockMark.uptimeNow) -> Bool {
        guard settings.isOn else { return false }
        guard let mark else { return true }
        let byClock = now.timeIntervalSince(mark.at), byUptime = uptime - mark.uptime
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
