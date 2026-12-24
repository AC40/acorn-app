import AcornKit
@preconcurrency import Contacts
import CoreLocation
@preconcurrency import EventKit
import Foundation
#if os(macOS)
import AppKit
#else
import HealthKit
import UIKit
#endif

/// The system's side of the consent.
@MainActor
public protocol ApplePermissions: AnyObject {
    func status(_ kind: AppleKind) -> ApplePermission
    /// Asks the system. The system shows its question only once.
    func request(_ kind: AppleKind) async -> ApplePermission
    func sendStatus(_ kind: AppleKind) -> ApplePermission?
    func openSettings(_ kind: AppleKind)
}

@MainActor
public final class SystemPermissions: ApplePermissions {
    public init() {}

    private static let healthAskedKey = "appleHealthAsked"
    #if os(iOS)
    private var location: LocationQuestion?
    #endif

    /// What the user answered while this app runs. EventKit's status call can
    /// go on saying "not determined" after the user allowed it, until the app
    /// starts again (seen on iOS 26.5); the answer itself is right.
    private var answered: [AppleKind: ApplePermission] = [:]

    public func status(_ kind: AppleKind) -> ApplePermission {
        let now = systemStatus(kind)
        return now == .notAsked ? answered[kind] ?? now : now
    }

    private func systemStatus(_ kind: AppleKind) -> ApplePermission {
        switch kind {
        case .calendar: Self.map(EKEventStore.authorizationStatus(for: .event))
        case .reminders: Self.map(EKEventStore.authorizationStatus(for: .reminder))
        case .contacts:
            switch CNContactStore.authorizationStatus(for: .contacts) {
            case .authorized: .granted
            case .notDetermined: .notAsked
            case .denied, .restricted: .denied
            #if os(iOS)
            case .limited: .limited
            #endif
            @unknown default: .denied
            }
        #if os(macOS)
        case .notes, .mail, .messages: Self.fullDiskAccess ? .granted : .denied
        case .location, .health: .denied
        #else
        case .location:
            switch CLLocationManager().authorizationStatus {
            case .authorizedAlways, .authorizedWhenInUse: .granted
            case .notDetermined: .notAsked
            default: .denied
            }
        case .health:
            !HKHealthStore.isHealthDataAvailable() ? .denied : UserDefaults.standard.bool(forKey: Self.healthAskedKey) ? .asked : .notAsked
        case .notes, .mail, .messages: .denied
        #endif
        }
    }

    private static func map(_ s: EKAuthorizationStatus) -> ApplePermission {
        switch s {
        case .fullAccess: .granted
        case .notDetermined: .notAsked
        default: .denied // also "add only": Acorn could not read anything
        }
    }

    /// nil when the system did not ask at all.
    private static func answer(_ ask: () async throws -> Bool) async -> ApplePermission? {
        (try? await ask()).map { $0 ? .granted : .denied }
    }

    public func request(_ kind: AppleKind) async -> ApplePermission {
        let now = status(kind)
        switch kind {
        case .calendar where now == .notAsked: answered[kind] = await Self.answer { try await EKEventStore().requestFullAccessToEvents() }
        case .reminders where now == .notAsked: answered[kind] = await Self.answer { try await EKEventStore().requestFullAccessToReminders() }
        case .contacts where now == .notAsked: answered[kind] = await Self.answer { try await CNContactStore().requestAccess(for: .contacts) }
        #if os(macOS)
        case .mail, .messages, .notes: await askToSend(kind)
        #else
        case .location where now == .notAsked:
            let q = LocationQuestion()
            location = q
            await q.ask()
            location = nil
        case .health where now == .notAsked:
            do {
                try await HKHealthStore().requestAuthorization(toShare: [], read: PhoneHealth.readTypes)
                UserDefaults.standard.set(true, forKey: Self.healthAskedKey)
            } catch {
                // This build of the app was signed without Health.
                return .denied
            }
        #endif
        default: break
        }
        return status(kind)
    }

    #if os(macOS)
    /// Full Disk Access has no question and no status call. This file is
    /// readable only with it, and trying never shows a question. (Trying the
    /// Notes folder first could.)
    static var fullDiskAccess: Bool {
        let probe = FileManager.default.homeDirectoryForCurrentUser.appending(path: "Library/Application Support/com.apple.TCC/TCC.db")
        guard let h = try? FileHandle(forReadingFrom: probe) else { return false }
        try? h.close()
        return true
    }

    private static func app(_ kind: AppleKind) -> ScriptedApp? {
        switch kind {
        case .mail: .mail
        case .messages: .messages
        case .notes: .notes
        default: nil
        }
    }

    private nonisolated static func automation(_ app: ScriptedApp, ask: Bool) -> ApplePermission? {
        let target = NSAppleEventDescriptor(bundleIdentifier: app.rawValue)
        return switch AEDeterminePermissionToAutomateTarget(target.aeDesc, typeWildCard, typeWildCard, ask) {
        case noErr: .granted
        case OSStatus(errAEEventNotPermitted): .denied
        case OSStatus(errAEEventWouldRequireUserConsent): .notAsked
        default: nil // the app does not run, so macOS does not say
        }
    }

    public func sendStatus(_ kind: AppleKind) -> ApplePermission? { Self.app(kind).flatMap { Self.automation($0, ask: false) } }

    /// macOS asks "Acorn wants to control Mail" now, while the user is here,
    /// and not later in the middle of a bot's work.
    private func askToSend(_ kind: AppleKind) async {
        guard let app = Self.app(kind) else { return }
        if NSRunningApplication.runningApplications(withBundleIdentifier: app.rawValue).isEmpty, let url = NSWorkspace.shared.urlForApplication(withBundleIdentifier: app.rawValue) {
            let c = NSWorkspace.OpenConfiguration()
            (c.activates, c.hides, c.addsToRecentItems) = (false, true, false)
            _ = try? await NSWorkspace.shared.openApplication(at: url, configuration: c)
        }
        _ = await Task.detached { Self.automation(app, ask: true) }.value
    }

    public func openSettings(_ kind: AppleKind) {
        let pane = switch kind {
        case .calendar: "Privacy_Calendars"
        case .reminders: "Privacy_Reminders"
        case .contacts: "Privacy_Contacts"
        case .notes, .mail, .messages: Self.fullDiskAccess ? "Privacy_Automation" : "Privacy_AllFiles"
        case .location, .health: "Privacy"
        }
        if let url = URL(string: "x-apple.systempreferences:com.apple.settings.PrivacySecurity.extension?\(pane)") { NSWorkspace.shared.open(url) }
    }
    #else
    public func sendStatus(_ kind: AppleKind) -> ApplePermission? { nil }

    public func openSettings(_ kind: AppleKind) {
        // Health permissions are changed in the Health app, not on Acorn's page.
        let page = kind == .health ? "x-apple-health://" : UIApplication.openSettingsURLString
        if let url = URL(string: page) { UIApplication.shared.open(url) }
    }
    #endif
}

#if os(iOS)
@MainActor
private final class LocationQuestion: NSObject, CLLocationManagerDelegate {
    private let manager = CLLocationManager()
    private var done: CheckedContinuation<Void, Never>?

    func ask() async {
        await withCheckedContinuation { c in
            done = c
            manager.delegate = self
            manager.requestWhenInUseAuthorization()
        }
    }

    nonisolated func locationManagerDidChangeAuthorization(_ manager: CLLocationManager) {
        // Called once at the start too, before the user answered.
        let open = manager.authorizationStatus == .notDetermined
        MainActor.assumeIsolated {
            guard !open else { return }
            done?.resume()
            done = nil
        }
    }
}
#endif
