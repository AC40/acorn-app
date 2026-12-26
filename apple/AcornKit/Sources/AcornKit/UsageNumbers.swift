import Foundation
import Observation

/// Anonymous numbers for the makers of Acorn: how many devices use it, which
/// versions, and which parts. They go to TelemetryDeck, only after the user
/// said yes, and never with a name, an address, a text or a count of anything
/// the user has. docs/PRIVACY.md lists every field; keep it in step.
///
/// The names of the TelemetryDeck app are in the Info.plist of released
/// builds. A build without them has no numbers and does not ask.
@MainActor @Observable
public final class UsageNumbers {
    public struct Project: Equatable, Sendable {
        public var app: String
        public var namespace: String
        public init?(app: String?, namespace: String?) {
            guard let app, let namespace, !app.isEmpty, !namespace.isEmpty else { return nil }
            self.app = app
            self.namespace = namespace
        }
    }

    public static let shared = UsageNumbers(
        project: Project(app: Bundle.main.object(forInfoDictionaryKey: "AcornTelemetryApp") as? String,
                         namespace: Bundle.main.object(forInfoDictionaryKey: "AcornTelemetryNamespace") as? String))

    static let choiceKey = "usageNumbers.share", idKey = "usageNumbers.id", sentKey = "usageNumbers.sent"

    /// Nil until the user has answered.
    public private(set) var shares: Bool?
    public var isAvailable: Bool { project != nil }
    /// The question is still open.
    public var asks: Bool { isAvailable && shares == nil }

    @ObservationIgnored private let project: Project?
    @ObservationIgnored private let transport: any HTTPTransport
    @ObservationIgnored private let defaults: UserDefaults
    @ObservationIgnored private let now: @Sendable () -> Date
    @ObservationIgnored private let quiet: @MainActor () -> Bool
    @ObservationIgnored private let session = UUID().uuidString
    @ObservationIgnored private var clock: Task<Void, Never>?
    @ObservationIgnored private var underway: Set<String> = []

    public init(project: Project?, transport: any HTTPTransport = URLSessionTransport(session: .private), defaults: UserDefaults = .standard,
                now: @escaping @Sendable () -> Date = { Date() }, quiet: @escaping @MainActor () -> Bool = { Demo.isOn }) {
        self.project = project
        self.transport = transport
        self.defaults = defaults
        self.now = now
        self.quiet = quiet
        shares = defaults.object(forKey: Self.choiceKey) as? Bool
    }

    /// Counts this device once a day while the app runs. Only the apps call it, not tests.
    public func start() {
        guard isAvailable, clock == nil else { return }
        clock = Task { [weak self] in
            while !Task.isCancelled {
                await self?.count("opened")
                try? await Task.sleep(for: .seconds(3600))
            }
        }
    }

    /// The user's answer. No also forgets the number of this device.
    public func share(_ yes: Bool) {
        shares = yes
        defaults.set(yes, forKey: Self.choiceKey)
        if yes {
            if clock != nil { Task { await count("opened") } }
        } else {
            defaults.removeObject(forKey: Self.idKey)
            defaults.removeObject(forKey: Self.sentKey)
        }
    }

    /// A part of Acorn was opened. Counted once a day.
    public func used(_ feature: Feature) {
        guard clock != nil else { return }
        Task { await count("used", feature: feature.rawValue) }
    }

    /// Sends one number, unless it went out today.
    func count(_ what: String, feature: String? = nil) async {
        guard let project, shares == true, !quiet() else { return }
        let key = [what, feature].compactMap { $0 }.joined(separator: ".")
        let today = now().formatted(.iso8601.year().month().day())
        var sent = defaults.dictionary(forKey: Self.sentKey) as? [String: String] ?? [:]
        guard sent[key] != today, underway.insert(key).inserted else { return }
        defer { underway.remove(key) }
        guard let request = Self.request(project, Self.event(what, feature: feature, project: project, device: device, session: session, at: now())),
              let (_, answer) = try? await transport.send(request), answer.statusCode == 200, shares == true else { return }
        sent = defaults.dictionary(forKey: Self.sentKey) as? [String: String] ?? [:]
        sent[key] = today
        defaults.set(sent, forKey: Self.sentKey)
    }

    /// A random number, made for this and used for nothing else.
    private var device: String {
        if let id = defaults.string(forKey: Self.idKey) { return id }
        let id = UUID().uuidString
        defaults.set(id, forKey: Self.idKey)
        return id
    }

    /// All that is ever sent.
    static func event(_ what: String, feature: String?, project: Project, device: String, session: String, at: Date) -> [String: String] {
        var e = [
            "appID": project.app,
            "clientUser": device,
            "sessionID": session,
            "receivedAt": at.formatted(.iso8601),
            "type": "Acorn.\(what)",
            "isTestMode": isTest ? "true" : "false",
            "TelemetryDeck.AppInfo.version": DeviceFacts.appVersion,
            "TelemetryDeck.AppInfo.buildNumber": DeviceFacts.build,
            "TelemetryDeck.Device.operatingSystem": DeviceFacts.systemName,
            "TelemetryDeck.Device.platform": DeviceFacts.systemName,
            "TelemetryDeck.Device.systemMajorMinorVersion": DeviceFacts.systemVersion,
        ]
        if let feature { e["Acorn.feature"] = feature }
        return e
    }

    static func request(_ project: Project, _ event: [String: String]) -> URLRequest? {
        guard let url = URL(string: "https://nom.telemetrydeck.com/v3/\(project.namespace)/") else { return nil }
        var r = URLRequest(url: url, timeoutInterval: 20)
        r.httpMethod = "POST"
        r.setValue("application/json; charset=utf-8", forHTTPHeaderField: "Content-Type")
        r.httpBody = try? JSONEncoder().encode([event])
        return r
    }

    private static var isTest: Bool {
        #if DEBUG
        true
        #else
        false
        #endif
    }
}

/// What the app says about itself in feedback and in the numbers.
public enum DeviceFacts {
    public static var appVersion: String { Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "0" }
    public static var build: String { Bundle.main.object(forInfoDictionaryKey: "CFBundleVersion") as? String ?? "0" }
    public static var systemName: String {
        #if os(macOS)
        "macOS"
        #else
        "iOS"
        #endif
    }
    /// "26.1"
    public static var systemVersion: String {
        let v = ProcessInfo.processInfo.operatingSystemVersion
        return "\(v.majorVersion).\(v.minorVersion)"
    }
}
