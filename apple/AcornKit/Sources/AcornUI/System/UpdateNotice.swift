import AcornKit
import Foundation
import Observation

struct UpdateOffer: Equatable {
    struct Server: Equatable {
        var from: String
        var to: String
        var can: Bool
        var reason: String?
        var command: String?
        var busy: [String] = []
    }
    struct App: Equatable { var from: String, to: String }
    struct Linked: Equatable { var name: String, from: String, to: String }
    var server: Server?
    var mac: App?
    var phone: App?
    var linked: Linked?

    static let phoneWaits: TimeInterval = 86_400

    static func make(status: ServerUpdate?, latest: String?, since: Date?, app: String, isMac: Bool, linked: (name: String, version: String)? = nil, now: Date = .now) -> UpdateOffer? {
        var offer = UpdateOffer()
        if let status, status.can || status.command != nil, let new = status.offered(deviceFound: latest) {
            offer.server = Server(from: status.version, to: new, can: status.can, reason: status.reason, command: status.command, busy: status.busy)
        }
        if let latest, AcornRelease.isNewer(latest, than: app) {
            if isMac { offer.mac = App(from: app, to: latest) } else if since.map({ now.timeIntervalSince($0) > phoneWaits }) == true { offer.phone = App(from: app, to: latest) }
        }
        let next = offer.mac?.to ?? app
        if isMac, let linked, AcornRelease.isNewer(next, than: linked.version) { offer.linked = Linked(name: linked.name, from: linked.version, to: next) }
        return offer.count > 0 ? offer : nil
    }

    private var versions: [String] { [server?.to, mac?.to, phone?.to, linked?.to].compactMap(\.self) }
    var count: Int { versions.count }
    var version: String { versions.max { AcornRelease.isNewer($1, than: $0) } ?? "" }

    var canStart: Bool { server?.can == true || mac != nil || linked != nil }
}

@MainActor @Observable
final class UpdateNotice {
    #if os(macOS)
    static let shared = UpdateNotice(linked: { PhoneSetup.shared.installed.map { ($0.phone.name, $0.version) } }, installPhone: { await PhoneSetup.shared.updateNow() })
    #else
    static let shared = UpdateNotice()
    #endif

    enum Stage: Equatable {
        case offer(UpdateOffer)
        case waiting([String])
        case server(to: String, step: String?, away: Bool)
        case restarting(Int)
        case mac
        case macWaits
        case phone
        case question(Bool)
        case failed(String)
    }

    private(set) var status: ServerUpdate?
    private var isAway = false
    private var countdown: Int?
    private var problem: AcornError?
    private(set) var isAsking = false
    private var dismissed: String?

    @ObservationIgnored private var macFollows = false
    @ObservationIgnored private weak var store: AcornStore?
    @ObservationIgnored private var nap: Task<Void, Never>?
    @ObservationIgnored private var restart: Task<Void, Never>?
    @ObservationIgnored private let found: AppUpdate
    @ObservationIgnored private let defaults: UserDefaults
    @ObservationIgnored private let appVersion: String
    @ObservationIgnored private let isMac: Bool
    @ObservationIgnored private let second: Duration
    @ObservationIgnored private let installMac: @MainActor () async -> AcornError?
    @ObservationIgnored private let linked: @MainActor () -> (name: String, version: String)?
    @ObservationIgnored private let installPhone: @MainActor () async -> AcornError?
    private var isUpdatingPhone = false
    @ObservationIgnored var isBusyHere: @MainActor () -> Bool = { false }

    static let dismissedKey = "update.dismissed"

    init(found: AppUpdate = .shared, defaults: UserDefaults = .standard, appVersion: String = DeviceFacts.appVersion, isMac: Bool = UpdateNotice.onMac,
         second: Duration = .seconds(1), status: ServerUpdate? = nil, installMac: (@MainActor () async -> AcornError?)? = nil,
         linked: @escaping @MainActor () -> (name: String, version: String)? = { nil }, installPhone: @escaping @MainActor () async -> AcornError? = { nil }) {
        self.found = found
        self.defaults = defaults
        self.appVersion = appVersion
        self.isMac = isMac
        self.second = second
        self.status = status
        self.linked = linked
        self.installPhone = installPhone
        self.installMac = installMac ?? {
            #if os(macOS)
            await found.install()
            #endif
            return found.error
        }
        dismissed = defaults.string(forKey: Self.dismissedKey)
    }

    #if os(macOS)
    nonisolated static let onMac = true
    #else
    nonisolated static let onMac = false
    #endif

    var offer: UpdateOffer? {
        .make(status: status, latest: found.latest, since: found.since, app: appVersion, isMac: isMac, linked: linked())
    }

    var question: Bool? { found.question }

    func answer(follow: Bool) async { await found.answer(follow: follow) }

    var stage: Stage? {
        if let countdown { return .restarting(countdown) }
        #if os(macOS)
        if found.isWaiting { return .macWaits }
        #endif
        if found.isInstalling { return .mac }
        if isUpdatingPhone { return .phone }
        if let problem { return .failed(problem.message) }
        switch status?.state {
        case .running: return .server(to: status?.to ?? "", step: status?.step, away: isAway)
        case .waiting: return .waiting(status?.busy ?? [])
        case .failed where offer?.server != nil && offer?.version != dismissed: return .failed(status?.message ?? "")
        default: break
        }
        if let offer, offer.version != dismissed { return .offer(offer) }
        return question.map { .question($0) }
    }

    func watch(_ store: AcornStore) async {
        if self.store !== store {
            self.store = store
            (status, isAway, problem, macFollows) = (nil, false, nil, false)
        }
        while !Task.isCancelled {
            await read()
            let pause: Duration = switch status?.state {
            case .running: second * 1.5
            case .waiting: second * 10
            default: second * 1800
            }
            let nap = Task { _ = try? await Task.sleep(for: pause) }
            self.nap = nap
            await withTaskCancellationHandler { await nap.value } onCancel: { nap.cancel() }
        }
    }

    @ObservationIgnored private var starts = 0

    func read() async {
        guard let store, store.maySetUp, !Demo.isOn else { return }
        do {
            let before = status?.state, asked = starts
            var new = try await store.api.serverUpdate()
            if new.nightlies != found.nightlies, new.can || new.command != nil, new.state == .idle, new.checkedAt.map({ Date.now.timeIntervalSince($0) > 3_600 }) ?? true,
               let looked = try? await store.api.lookForServerUpdate() { new = looked }
            guard self.store === store, asked == starts else { return }
            (status, isAway) = (new, false)
            guard before == .running, new.state != .running else { return }
            if new.state != .failed {
                await store.refreshAll()
                followOnMac()
            }
            macFollows = false
        } catch {
            if status?.state == .running { isAway = true }
        }
    }

    enum Part { case all, server, mac, phone }
    @ObservationIgnored private var lastAsked = Part.all

    func tryAgain() async { await update(lastAsked) }

    func update(_ part: Part = .all, whenIdle: Bool = false) async {
        guard !isAsking, countdown == nil, !found.isInstalling, !isUpdatingPhone else { return }
        isAsking = true
        lastAsked = part
        problem = nil
        defer { isAsking = false }
        if status == nil { await read() }
        guard let offer else { return }
        guard part != .mac, part != .phone, offer.server?.can == true, let store else {
            switch part {
            case .server: break
            case .phone: await startPhone()
            case .mac: if offer.mac != nil { await startMac() }
            case .all: if offer.mac != nil { await startMac() } else if offer.linked != nil { await startPhone() }
            }
            return
        }
        do {
            let new = try await store.api.updateServer(whenIdle: whenIdle)
            macFollows = part == .all && offer.mac != nil && new.state == .running
            starts += 1
            status = new
            nap?.cancel()
        } catch { problem = AcornError.from(error) }
    }

    private func followOnMac() {
        guard macFollows, let offer, offer.mac != nil, offer.server == nil, !isBusyHere() else { return }
        restart = Task {
            for left in stride(from: 5, to: 0, by: -1) {
                countdown = left
                try? await Task.sleep(for: second)
                guard !Task.isCancelled else { return }
            }
            countdown = nil
            await startMac()
        }
    }

    func later() {
        restart?.cancel()
        countdown = nil
    }

    private func startMac() async {
        guard !isBusyHere() else {
            problem = AcornError(code: "recording", message: String(localized: "Acorn records right now. Update when the recording is done."))
            return
        }
        problem = await installMac()
    }

    private func startPhone() async {
        isUpdatingPhone = true
        defer { isUpdatingPhone = false }
        problem = await installPhone()
    }

    func cancel() async { await forget() }

    func dismiss() async {
        if let version = offer?.version ?? status?.to {
            dismissed = version
            defaults.set(version, forKey: Self.dismissedKey)
        }
        problem = nil
        if status?.state == .failed { await forget() }
    }

    private func forget() async {
        guard let store else { return }
        do { status = try await store.api.forgetServerUpdate() } catch { problem = AcornError.from(error) }
    }

    func setAuto(_ on: Bool) async {
        guard let store else { return }
        do { status = try await store.api.setServerAutoUpdate(on) } catch { problem = AcornError.from(error) }
    }
}
