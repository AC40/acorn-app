import AcornKit
import Foundation
import Observation

/// Holds the switches of this device, checks them for each request, and
/// answers. The server checks its own copy first; this is the check that
/// counts, because the data is here.
@MainActor @Observable
public final class AppleDataController: AppleDataHost {
    public let kinds: [AppleKind]
    public private(set) var report: AppleReport
    public private(set) var recent: [AppleUse] = []
    @ObservationIgnored public var onChange: (() -> Void)?
    /// Extra time to answer when the iPhone app leaves the screen.
    @ObservationIgnored public var onBusy: ((Bool) -> Void)?

    @ObservationIgnored private let actions: AppleActions
    @ObservationIgnored private let permissions: any ApplePermissions
    @ObservationIgnored private let defaults: UserDefaults
    @ObservationIgnored private var awake = true
    @ObservationIgnored private var away = false
    @ObservationIgnored private var running = 0
    /// The system's question is on the screen: there is no state to report yet.
    @ObservationIgnored private var asking = 0
    private var send: [AppleKind: ApplePermission] = [:]

    public init(kinds: [AppleKind], sources: AppleSources, permissions: any ApplePermissions, defaults: UserDefaults = .standard) {
        self.kinds = kinds
        self.actions = AppleActions(sources: sources)
        self.permissions = permissions
        self.defaults = defaults
        report = AppleReport(kinds: [:])
        report = read()
    }

    /// The system's own data on this device.
    public static func system() -> AppleDataController {
        var s = AppleSources()
        s.calendar = EventKitCalendar()
        s.reminders = EventKitReminders()
        let contacts = SystemContacts()
        s.contacts = contacts
        let permissions = SystemPermissions()
        #if os(macOS)
        s.notes = NotesDatabase()
        s.mail = MailDatabase()
        // Names in Messages only when the user shares contacts as well.
        let names = ContactNames(contacts: contacts) { await MainActor.run { isOn(.contacts, .standard) && permissions.status(.contacts).canRead } }
        s.messages = MessagesDatabase(name: { await names.name($0) })
        return AppleDataController(kinds: AppleKind.onMac, sources: s, permissions: permissions)
        #else
        s.location = PhoneLocation()
        s.health = PhoneHealth()
        // A build without the Health capability does not offer Health.
        let health = Bundle.main.object(forInfoDictionaryKey: "AcornHealth") as? String == "YES"
        return AppleDataController(kinds: AppleKind.onPhone.filter { $0 != .health || health }, sources: s, permissions: permissions)
        #endif
    }

    // MARK: Switches

    private static func key(_ kind: AppleKind) -> String { "appleData.\(kind.rawValue)" }
    static func isOn(_ kind: AppleKind, _ defaults: UserDefaults) -> Bool { defaults.bool(forKey: key(kind)) }

    private func read() -> AppleReport {
        AppleReport(awake: awake, away: away, kinds: Dictionary(uniqueKeysWithValues: kinds.map { ($0, AppleKindState(on: Self.isOn($0, defaults), permission: permissions.status($0))) }))
    }

    public func refresh() {
        guard asking == 0 else { return }
        let new = read()
        var send: [AppleKind: ApplePermission] = [:]
        for k in kinds where new[k].works { send[k] = permissions.sendStatus(k) }
        if send != self.send { self.send = send }
        guard new != report else { return }
        report = new
        onChange?()
    }

    public func turnOn(_ kind: AppleKind) async -> ApplePermission {
        guard kinds.contains(kind) else { return .denied }
        // On first, so that a permission given in the system's settings
        // later is enough.
        defaults.set(true, forKey: Self.key(kind))
        asking += 1
        let answer = await permissions.request(kind)
        asking -= 1
        refresh()
        return answer
    }

    public func turnOff(_ kind: AppleKind) {
        defaults.set(false, forKey: Self.key(kind))
        refresh()
    }

    public func sendPermission(_ kind: AppleKind) -> ApplePermission? { send[kind] }
    public func openSystemSettings(_ kind: AppleKind) { permissions.openSettings(kind) }

    /// The iPhone app comes to the front or leaves the screen.
    public func setAwake(_ on: Bool) {
        awake = on
        refresh()
    }

    /// Nobody is at this Mac, or somebody is back.
    public func setAway(_ on: Bool) {
        guard on != away else { return }
        away = on
        refresh()
    }

    // MARK: Requests

    public func perform(_ request: ComputerRequest) async throws -> JSONValue {
        guard let action = AppleAction(request: request.action), kinds.contains(action.kind) else {
            throw AcornError(code: AppleDataError.Code.unknownAction.rawValue, message: "This version of Acorn does not know \(request.action).")
        }
        let kind = action.kind
        do {
            guard Self.isOn(kind, defaults) else { throw AppleDataError(.kindOff) }
            guard permissions.status(kind).canRead else {
                refresh()
                throw AppleDataError(.permissionDenied)
            }
            running += 1
            if running == 1 { onBusy?(true) }
            defer {
                running -= 1
                if running == 0 { onBusy?(false) }
            }
            let result = try await actions.run(action, request.params)
            log(request, action, failed: false)
            return result
        } catch is CancellationError {
            log(request, action, failed: true)
            throw CancellationError()
        } catch {
            log(request, action, failed: true)
            let e = error as? AppleDataError ?? AppleDataError(.failed, error.localizedDescription)
            throw AcornError(code: e.code.rawValue, message: e.message)
        }
    }

    private func log(_ request: ComputerRequest, _ action: AppleAction, failed: Bool) {
        recent.insert(AppleUse(date: Date(), botName: request.botName, kind: action.kind, action: action.summary, failed: failed), at: 0)
        if recent.count > 30 { recent.removeLast(recent.count - 30) }
    }
}

/// Names for numbers and addresses, from the contacts, kept for some minutes.
actor ContactNames {
    private let contacts: any ContactSource
    private let allowed: @Sendable () async -> Bool
    private var names: [String: String] = [:]
    private var read: Date?

    init(contacts: any ContactSource, allowed: @escaping @Sendable () async -> Bool) {
        self.contacts = contacts
        self.allowed = allowed
    }

    func name(_ address: String) async -> String? {
        guard await allowed() else {
            (names, read) = ([:], nil)
            return nil
        }
        if read.map({ Date().timeIntervalSince($0) > 300 }) ?? true, let all = try? await contacts.contacts() {
            names = [:]
            for c in all where !c.name.isEmpty { for v in c.phones + c.emails { names[Self.key(v.value)] = c.name } }
            read = Date()
        }
        return names[Self.key(address)]
    }

    /// "+49 170 1234567" and "0170 1234567" are the same number: compare the
    /// last nine digits.
    static func key(_ s: String) -> String {
        s.contains("@") ? s.lowercased() : String(s.filter(\.isNumber).suffix(9))
    }
}
